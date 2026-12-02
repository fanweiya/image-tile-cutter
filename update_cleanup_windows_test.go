package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestUpdateCleanupReleasesWindowsFileLock(t *testing.T) {
	sourceExecutable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	directory, err := filepath.Abs(filepath.Join(".verification", fmt.Sprintf("update-cleanup-%d", os.Getpid())))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Error(err)
		}
	})
	executable := filepath.Join(directory, "ImageTileCutter.exe")
	backup := filepath.Join(directory, ".ImageTileCutter.exe.old-123")
	mixedCaseBackup := filepath.Join(directory, ".iMaGeTiLeCuTtEr.ExE.OLD-456")
	unrelated := filepath.Join(directory, ".Unrelated.exe.old-123")
	invalidPID := filepath.Join(directory, ".ImageTileCutter.exe.old-0")
	icon := filepath.Join(directory, "icon.png")
	iconBackup := filepath.Join(directory, ".icon.png.old-123")
	listBackup := filepath.Join(directory, "..mygo-files.old-123")
	for _, destination := range []string{executable, backup, mixedCaseBackup, unrelated, invalidPID} {
		copyCleanupInput(t, sourceExecutable, destination)
	}
	for _, destination := range []string{icon, iconBackup} {
		copyCleanupInput(t, filepath.Join("resources", "icon.png"), destination)
	}
	copyCleanupInput(t, sourceExecutable, listBackup)
	backupDirectory := filepath.Join(directory, ".icon.ico.old-123")
	if err := os.Mkdir(backupDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	filename, err := syscall.UTF16PtrFromString(backup)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := syscall.CreateFile(filename, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(backup); !errors.Is(err, syscall.Errno(32)) {
		if closeErr := syscall.CloseHandle(handle); closeErr != nil {
			t.Fatal(closeErr)
		}
		t.Fatalf("Windows 文件占用验证失败：%v", err)
	}
	released := make(chan error, 1)
	go func() {
		time.Sleep(500 * time.Millisecond)
		released <- syscall.CloseHandle(handle)
	}()
	cleanupErr := cleanupUpdateFiles(executable)
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if cleanupErr != nil {
		t.Fatal(cleanupErr)
	}
	for _, path := range []string{backup, mixedCaseBackup, iconBackup, listBackup} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("更新旧文件仍然存在：%s，%v", path, err)
		}
	}
	for _, path := range []string{executable, unrelated, invalidPID, icon, backupDirectory} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("保留文件或目录无法读取：%s，%v", path, err)
		}
	}
}

func copyCleanupInput(t *testing.T, source, destination string) {
	t.Helper()
	input, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := os.Create(destination)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(output, input)
	closeErr := output.Close()
	if copyErr != nil {
		t.Fatal(copyErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}
