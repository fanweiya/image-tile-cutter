package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func startUpdateCleanup() {
	go func() {
		executable, err := os.Executable()
		if err != nil {
			panic(err)
		}
		if err := cleanupUpdateFiles(executable); err != nil {
			panic(err)
		}
	}()
}

func cleanupUpdateFiles(executable string) error {
	directory := filepath.Dir(executable)
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	names := []string{filepath.Base(executable), "ImageTileCutter.exe", ".mygo-files", "icon.ico", "icon.png"}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !isUpdateBackup(entry.Name(), names) {
			continue
		}
		if err := removeUpdateBackup(filepath.Join(directory, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func isUpdateBackup(filename string, names []string) bool {
	separator := strings.LastIndexByte(filename, '-')
	if separator < 0 {
		return false
	}
	for _, name := range names {
		if !strings.EqualFold(filename[:separator+1], "."+name+".old-") {
			continue
		}
		pidText := filename[separator+1:]
		pid, err := strconv.ParseUint(pidText, 10, 32)
		return err == nil && pid > 0 && strconv.FormatUint(pid, 10) == pidText
	}
	return false
}

func removeUpdateBackup(path string) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := os.Remove(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if !errors.Is(err, syscall.Errno(5)) && !errors.Is(err, syscall.Errno(32)) && !errors.Is(err, syscall.Errno(33)) {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("清理更新旧文件超时：%w", err)
		}
		time.Sleep(min(200*time.Millisecond, remaining))
	}
}
