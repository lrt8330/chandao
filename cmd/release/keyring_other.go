//go:build !windows

package main

import "errors"

// 别的系统上没有 Windows 凭据管理器：签发私钥直接放在环境变量 NSGO_UPDATES_KEY
// 里交给 -build（CI 的做法），-init / -public 用不了。
var errNoSigningKey = errors.New("签发私钥要放在环境变量 NSGO_UPDATES_KEY 里")

func loadSigningKey() (string, error) {
	return "", errors.New("签发私钥的保存与读取只在 Windows 上支持；别的系统请直接设置环境变量 NSGO_UPDATES_KEY")
}

func saveSigningKey(string) error {
	return errors.New("签发私钥的保存只在 Windows 上支持")
}
