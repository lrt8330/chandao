package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/tsx/pkg"
)

// -verify：appcast 里的安装包要在同一个目录里，长度、SHA-256、签名都对得上，
// 而且是用 nsgo.yaml 里 updates.key 那把私钥签的；给目录或给文件都行。
func TestVerifyReleaseChecksHashSignatureAndKey(t *testing.T) {
	key, err := pkg.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	other, err := pkg.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	installer := []byte("fake installer bytes")
	installed := filepath.Join(dir, "app-setup.exe")
	if err := os.WriteFile(installed, installer, 0o644); err != nil {
		t.Fatal(err)
	}
	yaml := filepath.Join(dir, "nsgo.yaml")
	if err := os.WriteFile(yaml, []byte("name: app\nversion: 1.0.0\n\nupdates:\n  key: "+publicKeyOf(key)+"\n  automatic: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	appcast := filepath.Join(dir, "appcast-windows_x64.xml")
	writeAppcast := func(signature string) {
		t.Helper()
		feed := fmt.Sprintf(`<?xml version="1.0"?><rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle"><channel><item><enclosure url="https://example.com/releases/download/v1/app-setup.exe" length="%d" type="application/octet-stream" sparkle:sha256="%x" sparkle:edSignature="%s"/></item></channel></rss>`,
			len(installer), sha256.Sum256(installer), signature)
		if err := os.WriteFile(appcast, []byte(feed), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	signed := base64.StdEncoding.EncodeToString(ed25519.Sign(key, installer))

	writeAppcast(signed)
	if err := verifyRelease(appcast, yaml); err != nil {
		t.Fatalf("a signed, intact release was refused: %v", err)
	}
	if err := verifyRelease(dir, yaml); err != nil {
		t.Fatalf("verifying the directory: %v", err)
	}

	// 安装包被改过：哈希对不上。
	if err := os.WriteFile(installed, []byte("tampered installer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyRelease(appcast, yaml); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("a tampered installer passed: %v", err)
	}
	if err := os.WriteFile(installed, installer, 0o644); err != nil {
		t.Fatal(err)
	}

	// 另一把私钥签的。
	writeAppcast(base64.StdEncoding.EncodeToString(ed25519.Sign(other, installer)))
	if err := verifyRelease(appcast, yaml); err == nil || !strings.Contains(err.Error(), "签名不是") {
		t.Fatalf("a release signed by another key passed: %v", err)
	}

	// 没签。
	writeAppcast("")
	if err := verifyRelease(appcast, yaml); err == nil || !strings.Contains(err.Error(), "没签全") {
		t.Fatalf("an unsigned release passed: %v", err)
	}

	// 安装包不在同一个目录里。
	if err := os.Remove(installed); err != nil {
		t.Fatal(err)
	}
	writeAppcast(signed)
	if err := verifyRelease(appcast, yaml); err == nil || !strings.Contains(err.Error(), "不在") {
		t.Fatalf("a release without its installer passed: %v", err)
	}
}

// yamlUpdatesKey 只认 updates 段里的 key，注释掉的行不算。
func TestYAMLUpdatesKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nsgo.yaml")
	content := "name: app\nupdates:\n  # key: not-this-one\n  key: the-public-key\n  automatic: true\nother:\n  key: another-key\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := yamlUpdatesKey(path); err != nil || got != "the-public-key" {
		t.Fatalf("yamlUpdatesKey = %q, %v", got, err)
	}
	if err := os.WriteFile(path, []byte("name: app\nupdates:\n  automatic: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := yamlUpdatesKey(path); err == nil {
		t.Fatal("a yaml without updates.key passed")
	}
}
