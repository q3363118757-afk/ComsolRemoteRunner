package sshclient

import (
	"errors"
	"strings"
	"testing"
)

func TestFriendlySSHErrorDiagnostics(t *testing.T) {
	dialCases := []struct {
		raw  string
		want string
	}{
		{"dial tcp 192.168.1.10:22: connectex: No connection could be made because the target machine actively refused it.", "22 端口拒绝连接"},
		{"dial tcp 192.168.1.10:22: i/o timeout", "IP 地址已变更"},
		{"dial tcp: lookup badhost: no such host", "无法解析服务器地址"},
		{"dial tcp 192.168.1.10:22: connect: host is unreachable", "无法路由到工作站"},
	}
	for _, tc := range dialCases {
		got := formatDialError("192.168.1.10:22", errors.New(tc.raw)).Error()
		if !strings.Contains(got, tc.want) {
			t.Errorf("formatDialError(%q) = %q, want substring %q", tc.raw, got, tc.want)
		}
	}

	hsCases := []struct {
		raw  string
		want string
	}{
		{"ssh: handshake failed: ssh: unable to authenticate, attempted methods [none password], no supported methods remain", "用户名或密码错误"},
		{"ssh: handshake failed: ssh: unexpected message type 51 (expected 60)", "用户名或密码错误"},
		{"ssh: handshake failed: read tcp 192.168.1.2:50000->192.168.1.10:22: i/o timeout", "sshd 服务假死"},
		{"ssh: handshake failed: EOF", "sshd 服务假死"},
	}
	for _, tc := range hsCases {
		got := formatSSHHandshakeError("192.168.1.10:22", errors.New(tc.raw)).Error()
		if !strings.Contains(got, tc.want) {
			t.Errorf("formatSSHHandshakeError(%q) = %q, want substring %q", tc.raw, got, tc.want)
		}
	}
}
