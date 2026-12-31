package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"testing"
	"time"
)

func TestReleaseRoutes(t *testing.T) {
	s := newReleaseSource()
	direct := s.github + "latest/download/" + manifestFile
	links := s.locations("latest/download", manifestFile)
	if len(links) != 3 || links[0] != direct || links[1] != "https://gh-proxy.com/"+direct || links[2] != "https://gh-proxy.org/"+direct {
		t.Fatal(links)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Manifest(ctx, false); err != context.Canceled {
		t.Fatalf("取消检查更新失败 %v", err)
	}
}

func TestPublishedUpdateIntegrity(t *testing.T) {
	s := newReleaseSource()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	data, err := s.fetch(ctx, s.github+"latest/download/"+manifestFile, 1<<20, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var m releaseManifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if !releaseVersion.MatchString(m.Version) || m.Size <= 0 || m.Size > maxPackage {
		t.Fatal("发布版本或大小无效")
	}
	// 首次切换前的正式版只有完整包签名，直接从对应 GitHub 标签核验。
	if m.Version != "0.2.10" {
		if _, err := s.verifiedManifest(data); err != nil {
			t.Fatal(err)
		}
	}
	pkg, err := s.fetch(ctx, s.archiveURL(m.Version), m.Size, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(pkg)
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil || int64(len(pkg)) != m.Size || !ed25519.Verify(s.key, hash[:], sig) {
		t.Fatal("GitHub 正式版完整包校验失败")
	}
	t.Logf("%s %d bytes %x", m.Version, len(pkg), hash)
}

func TestPublishedReleaseRoutes(t *testing.T) {
	if os.Getenv("MYGO_VERIFY_ROUTES") != "1" {
		t.Skip("设置 MYGO_VERIFY_ROUTES=1 核验上线后的三个下载地址")
	}
	s := newReleaseSource()
	ctx := t.Context()
	reader, err := s.Manifest(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var selected releaseManifest
	if err := json.NewDecoder(reader).Decode(&selected); err != nil || selected.Version != appVersion {
		t.Fatalf("最新版本 %s，预期 %s，%v", selected.Version, appVersion, err)
	}
	body, err := s.Open(ctx, selected.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if size, err := io.Copy(io.Discard, body); err != nil || size != selected.Size {
		t.Fatal("更新下载失败", err)
	}
	files := s.locations("download/v"+appVersion, s.stem+"-"+appVersion+"-windows-amd64.tar.gz")
	for i, link := range s.locations("latest/download", manifestFile) {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			data, err := s.fetch(ctx, link, 1<<20, 20*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			m, err := s.verifiedManifest(data)
			if err != nil || m.Version != appVersion || m.SHA256 != selected.SHA256 {
				t.Fatalf("清单 %s %s %v", link, m.Version, err)
			}
			b, err := s.fetch(ctx, files[i], m.Size, time.Minute)
			if err != nil || int64(len(b)) != m.Size || fmt.Sprintf("%x", sha256.Sum256(b)) != m.SHA256 {
				t.Fatalf("完整包 %s %v", files[i], err)
			}
			t.Log(link, m.Version, len(b), m.SHA256)
		})
	}
}

// 清单新鲜度：旧版本回放与未来日期必须拒绝，同版与新版放行。
func TestVerifiedManifestFreshness(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &releaseSource{github: "https://github.com/fanweiya/image-tile-cutter/releases/", stem: "imagetilecutter", key: pub}
	build := func(version string, date time.Time) []byte {
		digest := sha256.Sum256([]byte("pkg"))
		m := releaseManifest{
			Version: version, Date: date.UTC().Format(time.RFC3339),
			URL: s.archiveURL(version), Size: 3,
			Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, digest[:])),
			SHA256:    fmt.Sprintf("%x", digest),
		}
		proof := "mygo-feed-v1\n" + m.Version + "\n" + m.URL + "\n3\n" + m.Signature + "\n" + m.Date + "\n" + m.SHA256 + "\n" + fmt.Sprintf("%x", sha256.Sum256(nil)) + "\n"
		m.FeedSignature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(proof)))
		b, _ := json.Marshal(m)
		return b
	}
	now := time.Now()
	if _, err := s.verifiedManifest(build(appVersion, now)); err != nil {
		t.Fatalf("同版清单应放行：%v", err)
	}
	if _, err := s.verifiedManifest(build("99.0.0", now)); err != nil {
		t.Fatalf("新版清单应放行：%v", err)
	}
	if _, err := s.verifiedManifest(build("0.0.1", now)); err == nil {
		t.Fatal("旧版本回放应拒绝")
	}
	if _, err := s.verifiedManifest(build(appVersion, now.Add(48*time.Hour))); err == nil {
		t.Fatal("未来日期应拒绝")
	}
	if compareVersion("0.2.10", "0.2.9") != 1 || compareVersion("0.2.9", "0.2.10") != -1 || compareVersion("1.0.0", "1.0.0") != 0 {
		t.Fatal("compareVersion 结果错误")
	}
}
