//go:build windows

package main

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

// 签发私钥保存在 Windows 凭据管理器里（按用户加密，只在本机这份用户配置里，
// 不随域账号漫游）：目标名 dev.chandao.zentaotray/updates-key，内容是私钥的
// base64，和 nsgo.yaml 里 updates.key 的公钥配对。
const (
	signingKeyTarget = "dev.chandao.zentaotray/updates-key"
	signingKeyUser   = "updates-key"

	credTypeGeneric         = 1
	credPersistLocalMachine = 2
	errorNotFound           = syscall.Errno(1168)
)

var errNoSigningKey = errors.New("还没有签发密钥：先运行 go run ./cmd/release -init")

var (
	advapi32   = syscall.NewLazyDLL("advapi32.dll")
	credWriteW = advapi32.NewProc("CredWriteW")
	credReadW  = advapi32.NewProc("CredReadW")
	credFree   = advapi32.NewProc("CredFree")
)

// credential 对应 Windows 的 CREDENTIALW。
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        [2]uint32
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

func loadSigningKey() (string, error) {
	target, err := syscall.UTF16PtrFromString(signingKeyTarget)
	if err != nil {
		return "", err
	}
	// c 是系统分配的那份凭据，用完由 CredFree 释放。
	var c *credential
	if r, _, callErr := credReadW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&c))); r == 0 {
		if errors.Is(callErr, errorNotFound) {
			return "", errNoSigningKey
		}
		return "", fmt.Errorf("凭据管理器：读取失败: %w", callErr)
	}
	defer credFree.Call(uintptr(unsafe.Pointer(c)))
	if c.CredentialBlobSize == 0 || c.CredentialBlob == nil {
		return "", errNoSigningKey
	}
	return string(unsafe.Slice(c.CredentialBlob, c.CredentialBlobSize)), nil
}

func saveSigningKey(secret string) error {
	target, err := syscall.UTF16PtrFromString(signingKeyTarget)
	if err != nil {
		return err
	}
	user, err := syscall.UTF16PtrFromString(signingKeyUser)
	if err != nil {
		return err
	}
	blob := []byte(secret)
	c := credential{
		Type: credTypeGeneric, TargetName: target, Persist: credPersistLocalMachine, UserName: user,
		CredentialBlobSize: uint32(len(blob)), CredentialBlob: &blob[0],
	}
	if r, _, callErr := credWriteW.Call(uintptr(unsafe.Pointer(&c)), 0); r == 0 {
		return fmt.Errorf("凭据管理器：保存失败: %w", callErr)
	}
	return nil
}
