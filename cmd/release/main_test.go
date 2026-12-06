package main

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/tsx/pkg"
)

// 构建命令：私钥只进环境变量，不进参数；环境里原有的 NSGO_UPDATES_KEY 换成
// 这次的，不留两份。
func TestBuildCommandCarriesTheKeyOnlyInTheEnvironment(t *testing.T) {
	cmd := buildCommand("go", []string{"tool", "nsgo", "build", "-target", "windows_x64"}, "the-secret-key",
		[]string{"PATH=/bin", "NSGO_UPDATES_KEY=stale", "HOME=/home/me"})
	keys := 0
	for _, entry := range cmd.Env {
		if strings.HasPrefix(entry, updatesKeyEnv+"=") {
			keys++
			if entry != updatesKeyEnv+"=the-secret-key" {
				t.Fatalf("env has %q", entry)
			}
		}
	}
	if keys != 1 {
		t.Fatalf("env has %d entries for %s: %v", keys, updatesKeyEnv, cmd.Env)
	}
	joined := strings.Join(cmd.Env, "\n")
	for _, kept := range []string{"PATH=/bin", "HOME=/home/me"} {
		if !strings.Contains(joined, kept) {
			t.Errorf("env lost %q", kept)
		}
	}
	for _, arg := range cmd.Args {
		if strings.Contains(arg, "the-secret-key") {
			t.Fatalf("the key leaked into the arguments: %v", cmd.Args)
		}
	}
}

// buildRelease 先用环境里的私钥，没有才去凭据管理器取；两处都没有时说明该先
// -init；私钥不像私钥、没有参数时都不去构建。
func TestBuildReleasePrefersTheEnvironment(t *testing.T) {
	key, err := pkg.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	encoded := pkg.EncodeSecretKey(key)
	var built *exec.Cmd
	run := func(cmd *exec.Cmd) error {
		built = cmd
		return nil
	}
	fromEnvironment := func(string) string { return encoded }
	neverLoad := func() (string, error) {
		t.Fatal("went to the credential manager although the environment has a key")
		return "", nil
	}
	if err := buildRelease([]string{"-target", "windows_x64"}, fromEnvironment, neverLoad, run); err != nil || built == nil {
		t.Fatalf("build with a key from the environment: built %v, %v", built, err)
	}
	// 环境里没有：从凭据管理器取，取到的私钥进环境变量。
	built = nil
	loaded := false
	if err := buildRelease([]string{"-target", "windows_x64"}, func(string) string { return "" }, func() (string, error) {
		loaded = true
		return encoded, nil
	}, run); err != nil || built == nil || !loaded {
		t.Fatalf("build with a key from the credential manager: built %v, loaded %v, %v", built != nil, loaded, err)
	}
	if !strings.Contains(strings.Join(built.Env, "\n"), updatesKeyEnv+"="+encoded) {
		t.Fatalf("the key from the credential manager did not reach the build: %v", built.Env)
	}

	built = nil
	err = buildRelease([]string{"-target", "windows_x64"}, func(string) string { return "" }, func() (string, error) {
		return "", errNoSigningKey
	}, run)
	if !errors.Is(err, errNoSigningKey) || built != nil {
		t.Fatalf("build without any key: built %v, %v", built != nil, err)
	}
	built = nil
	if err := buildRelease([]string{"-target", "windows_x64"}, func(string) string { return "not a key" }, nil, run); err == nil || built != nil {
		t.Fatalf("build with something that is not a key: built %v, %v", built != nil, err)
	}
	built = nil
	if err := buildRelease(nil, fromEnvironment, nil, run); err == nil || built != nil {
		t.Fatalf("build without arguments: built %v, %v", built != nil, err)
	}
}
