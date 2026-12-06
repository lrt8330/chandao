// Command release 构建带应用内更新的发布件。
//
// 发布件（安装包与 appcast）要用 nsgo.yaml 里 updates.key 对应的私钥签名，
// go tool nsgo build 从环境变量 NSGO_UPDATES_KEY 读它。这个命令把私钥保存在
// Windows 凭据管理器里（目标名 dev.chandao.zentaotray/updates-key，按用户加密），
// 构建时才放进子进程的环境：私钥不进仓库，不出现在命令行、文件和日志里。
//
//	go run ./cmd/release -init     生成一对签发密钥并保存私钥，打印公钥（填进
//	                               nsgo.yaml 的 updates.key）；已有密钥时要换一对
//	                               加 -force，换过之后旧公钥签过的安装包更新不到
//	                               新私钥签的版本
//	go run ./cmd/release -public   打印已保存的私钥对应的公钥
//	go run ./cmd/release -verify dist/releases/appcast-windows_x64.xml
//	                               发布前核对：appcast 里每个安装包的 SHA-256 与
//	                               EdDSA 签名都对得上，签名的公钥就是 updates.key
//	go run ./cmd/release -build -- -release-notes docs/releases/0.2.0.md
//	                               带着 NSGO_UPDATES_KEY 运行 go tool nsgo build，
//	                               -- 之后是它的参数
//
// 环境里已经有 NSGO_UPDATES_KEY 时（别的系统、CI）-build 原样用它。
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/nsgo-dev/nsgo/tsx/pkg"
)

// updatesKeyEnv 是 go tool nsgo build 读签发私钥的环境变量。
const updatesKeyEnv = "NSGO_UPDATES_KEY"

func main() {
	init := flag.Bool("init", false, "生成一对签发密钥并保存私钥，打印公钥")
	force := flag.Bool("force", false, "配合 -init：已有密钥时换一对")
	public := flag.Bool("public", false, "打印已保存的私钥对应的公钥")
	build := flag.Bool("build", false, "带着私钥运行 go tool nsgo build，它的参数写在 -- 之后")
	verify := flag.String("verify", "", "核对发布目录里的 appcast（文件路径，或含它的目录）")
	flag.Parse()
	if err := run(*init, *force, *public, *build, *verify, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(init, force, public, build bool, verify string, args []string) error {
	switch {
	case verify != "":
		return verifyRelease(verify, "nsgo.yaml")
	case init:
		return initSigningKey(force)
	case public:
		secret, err := loadSigningKey()
		if err != nil {
			return err
		}
		key, err := pkg.DecodeSecretKey(secret)
		if err != nil {
			return fmt.Errorf("保存的签发私钥不对: %w", err)
		}
		fmt.Println(publicKeyOf(key))
		return nil
	case build:
		return buildRelease(args, os.Getenv, loadSigningKey, runBuild)
	default:
		return errors.New("用法：release -init [-force] | -public | -build -- <go tool nsgo build 的参数> | -verify <appcast>")
	}
}

// initSigningKey 生成一对签发密钥并保存私钥。已经保存过时不覆盖：公钥写进了
// 已发布的安装包，换了私钥它们就再也更新不了。
func initSigningKey(force bool) error {
	if !force {
		if secret, err := loadSigningKey(); err == nil && strings.TrimSpace(secret) != "" {
			public := "（读不出来）"
			if key, err := pkg.DecodeSecretKey(strings.TrimSpace(secret)); err == nil {
				public = publicKeyOf(key)
			}
			return fmt.Errorf("已经保存过签发密钥（公钥 %s）；确实要换一对加 -force", public)
		}
	}
	key, err := pkg.GenerateKey()
	if err != nil {
		return err
	}
	if err := saveSigningKey(pkg.EncodeSecretKey(key)); err != nil {
		return err
	}
	fmt.Printf("公钥（填进 nsgo.yaml 的 updates.key）：%s\n", publicKeyOf(key))
	fmt.Println("私钥已存进 Windows 凭据管理器，没有写到别处。")
	return nil
}

// publicKeyOf 返回签发私钥对应的公钥，写法同 nsgo.yaml 的 updates.key。
func publicKeyOf(key ed25519.PrivateKey) string {
	return pkg.EncodePublicKey(key.Public().(ed25519.PublicKey))
}

// buildRelease 带着 NSGO_UPDATES_KEY 运行 go tool nsgo build：环境里已经有私钥
// 时原样用，否则由 load 从凭据管理器取。run 执行命令。
func buildRelease(args []string, getenv func(string) string, load func() (string, error), run func(*exec.Cmd) error) error {
	if len(args) == 0 {
		return errors.New("-build 后面要用 -- 给出 go tool nsgo build 的参数")
	}
	secret := strings.TrimSpace(getenv(updatesKeyEnv))
	if secret == "" {
		stored, err := load()
		if err != nil {
			return err
		}
		secret = strings.TrimSpace(stored)
	}
	if secret == "" {
		return errNoSigningKey
	}
	if _, err := pkg.DecodeSecretKey(secret); err != nil {
		return fmt.Errorf("签发私钥不对: %w", err)
	}
	fmt.Println("带着签发私钥运行 go tool nsgo build", strings.Join(args, " "))
	return run(buildCommand("go", append([]string{"tool", "nsgo", "build"}, args...), secret, os.Environ()))
}

// runBuild 执行构建命令；构建失败时用它的退出码退出。
func runBuild(cmd *exec.Cmd) error {
	if err := cmd.Run(); err != nil {
		var exited *exec.ExitError
		if errors.As(err, &exited) {
			os.Exit(exited.ExitCode())
		}
		return err
	}
	return nil
}

// buildCommand 组出构建命令：私钥只进环境变量，不进参数；环境里原有的
// NSGO_UPDATES_KEY 换成这次的，不留两份。
func buildCommand(name string, argv []string, secret string, environ []string) *exec.Cmd {
	env := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		if !strings.HasPrefix(entry, updatesKeyEnv+"=") {
			env = append(env, entry)
		}
	}
	cmd := exec.Command(name, argv...)
	cmd.Env = append(env, updatesKeyEnv+"="+secret)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd
}

// verifyRelease 核对发布目录里的 appcast：每一项的安装包都在 appcast 所在的
// 目录里，长度、SHA-256 与 EdDSA 签名都对得上，签名用的公钥就是 nsgo.yaml 里
// updates.key 的那把——发布前先过这一关，免得把签名不对、或者签错密钥的
// appcast 发出去（发出去的版本就再也更新不回来了）。
func verifyRelease(target, yamlPath string) error {
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	appcastPath := target
	if info.IsDir() {
		// 目标名里的架构是 NSGo 的写法（amd64 叫 x64），所以按前缀找。
		matches, err := filepath.Glob(filepath.Join(target, "appcast-"+runtime.GOOS+"_*.xml"))
		if err != nil || len(matches) != 1 {
			return fmt.Errorf("%s 里要正好有一个 %s 的 appcast", target, runtime.GOOS)
		}
		appcastPath = matches[0]
	}
	public, err := yamlUpdatesKey(yamlPath)
	if err != nil {
		return err
	}
	key, err := pkg.DecodePublicKey(public)
	if err != nil {
		return fmt.Errorf("nsgo.yaml 的 updates.key: %w", err)
	}
	items, err := readAppcast(appcastPath)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return fmt.Errorf("%s 里没有安装包", appcastPath)
	}
	dir := filepath.Dir(appcastPath)
	for _, item := range items {
		if item.signature == "" || item.sha256 == "" || item.url == "" {
			return fmt.Errorf("%s 里有一项没签全（地址、SHA-256、签名缺一不可）", appcastPath)
		}
		name, err := installerName(item.url)
		if err != nil {
			return fmt.Errorf("appcast 里的安装包地址不对（%q）: %w", item.url, err)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("appcast 里的安装包不在 %s 里: %w", dir, err)
		}
		if sum := fmt.Sprintf("%x", sha256.Sum256(data)); sum != item.sha256 || len(data) != item.length {
			return fmt.Errorf("%s 与 appcast 里写的不一致：SHA-256 %s / %s，长度 %d / %d", name, sum, item.sha256, len(data), item.length)
		}
		signature, err := base64.StdEncoding.DecodeString(item.signature)
		if err != nil {
			return fmt.Errorf("%s 的签名不是 base64: %w", name, err)
		}
		if !ed25519.Verify(key, data, signature) {
			return fmt.Errorf("%s 的签名不是 nsgo.yaml 里 updates.key 那把私钥签的", name)
		}
		fmt.Printf("✓ %s：%d 字节，SHA-256 与签名都对得上（%s）\n", name, len(data), item.url)
	}
	return nil
}

// installerName 是安装包地址里的文件名：安装包与 appcast 放在同一个发布目录里。
func installerName(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	return url.PathUnescape(path.Base(parsed.EscapedPath()))
}

// appcastItem 是 appcast 里的一项（一个安装包）。
type appcastItem struct {
	url, sha256, signature string
	length                 int
}

// readAppcast 读取 appcast 里各项的 enclosure。Sparkle 的属性带 sparkle: 前缀，
// 这里只认属性名，不依赖前缀怎么绑定。
func readAppcast(path string) ([]appcastItem, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var items []appcastItem
	inItem := false
	decoder := xml.NewDecoder(file)
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "item":
			inItem = true
			items = append(items, appcastItem{})
		case "enclosure":
			if !inItem {
				continue
			}
			item := &items[len(items)-1]
			for _, attr := range start.Attr {
				switch attr.Name.Local {
				case "url":
					item.url = attr.Value
				case "length":
					fmt.Sscanf(attr.Value, "%d", &item.length)
				case "sha256":
					item.sha256 = attr.Value
				case "edSignature":
					item.signature = attr.Value
				}
			}
		}
	}
	return items, nil
}

// yamlUpdatesKey 读 nsgo.yaml 里 updates 段的 key。
func yamlUpdatesKey(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("读不到 %s（要在仓库根目录运行）: %w", path, err)
	}
	inUpdates := false
	for _, line := range strings.Split(string(data), "\n") {
		text := strings.TrimSpace(strings.TrimPrefix(line, "#"))
		if text == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			inUpdates = text == "updates:"
			continue
		}
		if inUpdates && strings.HasPrefix(text, "key:") {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(text, "key:")), "\"'"), nil
		}
	}
	return "", fmt.Errorf("%s 里没有 updates.key", path)
}
