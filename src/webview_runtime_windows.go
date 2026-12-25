package main

import (
	"errors"
	"log"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	webView2ClientKey = `SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	webView2Download  = "https://developer.microsoft.com/microsoft-edge/webview2/#download-section"
)

// ensureWebView2Runtime is called before opening a manager window.
func ensureWebView2Runtime() error {
	if hasWebView2Runtime() {
		return nil
	}

	const message = "打开元提示词管理需要 Microsoft Edge WebView2 Evergreen Runtime。请从微软官网下载并安装后重试。"
	title := windows.StringToUTF16Ptr("Codex Prompt Enhancer")
	body := windows.StringToUTF16Ptr(message + "\r\n\r\n是否打开下载页面？\r\n" + webView2Download)
	const flags = windows.MB_YESNO | windows.MB_ICONWARNING | windows.MB_DEFBUTTON2
	button, err := windows.MessageBox(0, body, title, flags)
	const idYes = 6 // IDYES from winuser.h.
	if err != nil {
		log.Printf("Show WebView2 installation prompt: %v", err)
	} else if button == idYes {
		url := windows.StringToUTF16Ptr(webView2Download)
		if err := windows.ShellExecute(0, nil, url, nil, nil, windows.SW_SHOWNORMAL); err != nil {
			log.Printf("Open WebView2 download page: %v", err)
		}
	}
	return errors.New(message)
}

func hasWebView2Runtime() bool {
	// Microsoft's Evergreen detection checks the machine's 32-bit view and the current user.
	machine := webView2RegistryVersion(registry.LOCAL_MACHINE, registry.QUERY_VALUE|registry.WOW64_32KEY)
	return validWebView2Version(machine) ||
		validWebView2Version(webView2RegistryVersion(registry.CURRENT_USER, registry.QUERY_VALUE))
}

func webView2RegistryVersion(root registry.Key, access uint32) string {
	key, err := registry.OpenKey(root, webView2ClientKey, access)
	if err != nil {
		return ""
	}
	defer key.Close()

	version, _, err := key.GetStringValue("pv")
	if err != nil {
		return ""
	}
	return version
}

func validWebView2Version(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 4 {
		return false
	}
	var nonZero bool
	for _, part := range parts {
		value, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return false
		}
		nonZero = nonZero || value != 0
	}
	return nonZero
}
