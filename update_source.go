package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/netproxy"
)

//go:embed mygo.json
var releaseConfig []byte

const (
	manifestFile = "update-windows-amd64.json"
	maxPackage   = 64 << 20
)

var releaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)

type releaseSource struct {
	github, stem string
	key          ed25519.PublicKey
	client       *http.Client
}

type releaseManifest struct {
	Version       string `json:"version"`
	Notes         string `json:"notes"`
	Date          string `json:"date"`
	URL           string `json:"url"`
	Size          int64  `json:"size"`
	Signature     string `json:"signature"`
	SHA256        string `json:"sha256"`
	Sums          string `json:"sums"`
	FeedSignature string `json:"feedSignature"`
}

func newReleaseSource() *releaseSource {
	var app struct {
		Name    string
		Updates struct{ GitHub, PublicKey string }
	}
	if err := json.Unmarshal(releaseConfig, &app); err != nil {
		panic(err)
	}
	key, err := base64.StdEncoding.DecodeString(app.Updates.PublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		panic("更新公钥无效")
	}
	repo := app.Updates.GitHub
	stem := strings.ToLower(app.Name)
	if repo != "fanweiya/image-tile-cutter" || strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(repo, "fanweiya/")), "-", "") != stem {
		panic("更新仓库无效")
	}
	client := &http.Client{Transport: netproxy.Transport(), CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 6 || r.URL.Scheme != "https" || r.URL.User != nil {
			return errors.New("更新下载重定向无效")
		}
		return nil
	}}
	return &releaseSource{"https://github.com/" + repo + "/releases/", stem, key, client}
}

func configureUpdates() {
	mygo.Updater.SetSource(newReleaseSource())
}

func (s *releaseSource) locations(path, file string) []string {
	direct := s.github + path + "/" + file
	return []string{direct, "https://gh-proxy.com/" + direct, "https://gh-proxy.org/" + direct}
}

func (s *releaseSource) archiveURL(version string) string {
	return s.github + "download/v" + version + "/" + s.stem + "-" + version + "-windows-amd64.tar.gz"
}

func (s *releaseSource) fetch(ctx context.Context, link string, limit int64, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mygo-updater")
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		return nil, fmt.Errorf("HTTP %d，文件大小 %d", resp.StatusCode, resp.ContentLength)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("更新文件超过大小限制")
	}
	return b, nil
}

// compareVersion 比较两个 x.y.z 版本，a<b 返回 -1，相等 0，a>b 返回 1。
// 调用前版本格式已由 releaseVersion 校验。
func compareVersion(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range pa {
		na, _ := strconv.Atoi(pa[i])
		nb, _ := strconv.Atoi(pb[i])
		if na != nb {
			if na < nb {
				return -1
			}
			return 1
		}
	}
	return 0
}

func (s *releaseSource) verifiedManifest(b []byte) (releaseManifest, error) {
	var m releaseManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	if !releaseVersion.MatchString(m.Version) || m.URL != s.archiveURL(m.Version) ||
		m.Size <= 0 || m.Size > maxPackage || strings.ContainsAny(m.Date, "\r\n") {
		return m, errors.New("更新清单版本、地址或大小无效")
	}
	date, err := time.Parse(time.RFC3339, m.Date)
	if err != nil {
		return m, err
	}
	// 防代理回放旧清单：版本只升不降，低于当前版本的一律拒绝；
	// 日期不许来自未来（容忍一天时钟偏差），旧清单靠版本检查挡住，
	// 不设过期窗，免得长期无新版时正常更新也被拒。
	if compareVersion(m.Version, appVersion) < 0 {
		return m, errors.New("更新清单版本低于当前版本，疑似回放旧清单")
	}
	if date.After(time.Now().Add(24 * time.Hour)) {
		return m, errors.New("更新清单日期来自未来")
	}
	digest, err := hex.DecodeString(m.SHA256)
	if err != nil || len(digest) != sha256.Size {
		return m, errors.New("更新清单摘要无效")
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil || base64.StdEncoding.EncodeToString(sig) != m.Signature || !ed25519.Verify(s.key, digest, sig) {
		return m, errors.New("更新包签名无效")
	}
	proof := strings.Join([]string{"mygo-feed-v1", m.Version, m.URL, strconv.FormatInt(m.Size, 10),
		m.Signature, m.Date, m.SHA256, fmt.Sprintf("%x", sha256.Sum256([]byte(m.Sums))), m.Notes}, "\n")
	signature, err := base64.StdEncoding.DecodeString(m.FeedSignature)
	if err != nil || !ed25519.Verify(s.key, []byte(proof), signature) {
		return m, errors.New("更新清单签名无效")
	}
	return m, nil
}

func (s *releaseSource) Manifest(ctx context.Context, _ bool) (io.ReadCloser, error) {
	var failures []error
	for _, link := range s.locations("latest/download", manifestFile) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := s.fetch(ctx, link, 1<<20, 6*time.Second)
		if err == nil {
			var m releaseManifest
			m, err = s.verifiedManifest(data)
			if err == nil {
				// 仅在内存中传递已签名的大小和摘要，支持多次检查和并发安装。
				m.URL += "#" + strconv.FormatInt(m.Size, 10) + "." + m.SHA256
				encoded, err := json.Marshal(m)
				if err != nil {
					return nil, err
				}
				return io.NopCloser(bytes.NewReader(encoded)), nil
			}
		}
		failures = append(failures, fmt.Errorf("%s: %w", link, err))
	}
	return nil, errors.Join(failures...)
}

func (s *releaseSource) Open(ctx context.Context, address string) (io.ReadCloser, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	sizeText, checksum, _ := strings.Cut(u.Fragment, ".")
	size, err := strconv.ParseInt(sizeText, 10, 64)
	if err != nil || size <= 0 || size > maxPackage || len(checksum) != sha256.Size*2 {
		return nil, errors.New("更新包信息无效")
	}
	raw, _, _ := strings.Cut(address, "#")
	version, file, _ := strings.Cut(strings.TrimPrefix(raw, s.github+"download/v"), "/")
	if !releaseVersion.MatchString(version) || raw != s.archiveURL(version) {
		return nil, errors.New("更新包地址无效")
	}
	var failures []error
	for _, link := range s.locations("download/v"+version, file) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := s.fetch(ctx, link, size, 55*time.Second)
		if err == nil {
			if int64(len(data)) == size && fmt.Sprintf("%x", sha256.Sum256(data)) == checksum {
				// MyGo 在安装前还会独立核验完整包的 Ed25519 签名。
				return io.NopCloser(bytes.NewReader(data)), nil
			}
			err = errors.New("更新包大小或摘要与签名清单不符")
		}
		failures = append(failures, fmt.Errorf("%s: %w", link, err))
	}
	return nil, errors.Join(failures...)
}
