package main

import (
	"strings"
	"testing"
	"time"
)

func TestProgramResumeReportMatchesTheProtocol(t *testing.T) {
	// The example report of the specification.
	command := []string{"nvim", "-S", "/home/user/.local/state/nvim/sessions/8f2c1d.vim"}
	want := "\x1b]7577;pid=74877:time=1795543200:argv=bnZpbQ==,LVM=,L2hvbWUvdXNlci8ubG9jYWwvc3RhdGUvbnZpbS9zZXNzaW9ucy84ZjJjMWQudmlt:mac=9dbb99bfb856749a87563839d7ce9062818d78cf25909db93f309e0cd3b1909b\x1b\\"
	if got := programResumeReport("dummy-token-replace-me", 74877, time.Unix(1795543200, 0), command); got != want {
		t.Fatalf("report = %q\nwant     %q", got, want)
	}
	for name, command := range map[string][]string{
		"control character": {"galpon", "a\nb"},
		"invalid UTF-8":     {"galpon", "\xff"},
		"too long":          {"galpon", strings.Repeat("a", maxProgramResumeBytes)},
	} {
		if got := programResumeReport("token", 1, time.Unix(1, 0), command); got != "" {
			t.Errorf("%s: report = %q, want none", name, got)
		}
	}
}
