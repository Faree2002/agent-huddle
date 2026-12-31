//go:build windows

package main

import (
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Faree2002/agent-huddle/internal/server"
)

func TestNotifyIconDataMatchesWindows(t *testing.T) {
	want := map[uintptr]uintptr{8: 976, 4: 956}[unsafe.Sizeof(uintptr(0))]
	if got := unsafe.Sizeof(notifyIconData{}); got != want {
		t.Errorf("notifyIconData is %d bytes, NOTIFYICONDATAW is %d", got, want)
	}
}

func TestPutUTF16NeverCutsACharacter(t *testing.T) {
	dst := make([]uint16, 5)
	for in, want := range map[string]string{"hola": "hola", "holas": "hola", "abc😀": "abc", "ab😀": "ab😀", "a\x00b": "a", "": ""} {
		putUTF16(dst, in)
		if got := windows.UTF16ToString(dst); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestSessionPanelIsSafeInsideTheScript(t *testing.T) {
	if got := sessionPanel(`a'b"c\d</script>`); strings.ContainsAny(got, `'"\<>`) {
		t.Errorf("unsafe route: %s", got)
	}
	if got := sessionPanel(""); got != "" {
		t.Errorf("the sample opens %q", got)
	}
}

func TestNoticeText(t *testing.T) {
	perm, text := noticeText(server.Notice{SessionID: "s", Agent: "Codex", Project: "demo"})
	ask, none := noticeText(server.Notice{SessionID: "s", Agent: "Codex", Question: true})
	if !strings.Contains(perm, "Codex") || text != "demo" || perm == ask || none == "" {
		t.Errorf("got %q / %q and %q / %q", perm, text, ask, none)
	}
}
