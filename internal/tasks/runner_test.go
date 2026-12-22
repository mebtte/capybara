package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTaskScript(t *testing.T) {
	t.Setenv("CAPYBARA_TEST_PRIVATE", "secret")
	// read 必须读到 EOF, 之后的代码仍然完整交给解释器.
	result := runScript(Definition{Interpreter: "sh", Code: "read value && exit 9\r\n" +
		"printf '%s:%s' \"$USER\" \"$CAPYBARA_TEST_PRIVATE\"\r\nprintf error >&2\r\nexit 7\r\n"}, time.Second)
	if result.status != "failed" || result.exitCode == nil || *result.exitCode != 7 || result.output != "root:error" {
		t.Fatalf("result = %+v", result)
	}

	for _, tc := range []struct{ interpreter, script string }{
		{"sh", "printf success\n"},
		{"bash", "printf '%s' \"$([[ -n $BASH_VERSION ]] && echo success)\"\n"},
		{"python3", "import sys\nsys.stdout.write('success')\n"},
	} {
		if _, err := os.Stat(InterpreterPath(tc.interpreter)); err != nil {
			continue
		}
		t.Run(tc.interpreter, func(t *testing.T) {
			result := runScript(Definition{Interpreter: tc.interpreter, Code: tc.script}, 5*time.Second)
			if result.status != "success" || result.exitCode == nil || *result.exitCode != 0 || !strings.HasSuffix(result.output, "success") {
				t.Fatalf("result = %+v", result)
			}
		})
	}
}

func TestTaskOutputLimit(t *testing.T) {
	for _, raw := range []string{strings.Repeat("a", maxOutput), strings.Repeat("中", maxOutput),
		strings.Repeat("A\xff", maxOutput/2), strings.Repeat("\x00", maxOutput+1)} {
		var output scriptOutput
		if n, err := output.Write([]byte(raw)); err != nil || n != len(raw) {
			t.Fatal(n, err)
		}
		got := output.text()
		if !utf8.ValidString(got) || len(got) > maxOutput {
			t.Fatalf("invalid output, length %d", len(got))
		}
		if utf8.ValidString(raw) && len(raw) <= maxOutput {
			if got != raw {
				t.Fatal("exactly full output truncated")
			}
		} else if !strings.HasSuffix(got, "[输出已截断]") {
			t.Fatal("missing truncation marker")
		}
	}
	result := runScript(Definition{Interpreter: "sh", Code: "i=0; while [ $i -lt 512 ]; do printf '%512s' x >&2; i=$((i+1)); done"}, 5*time.Second)
	if result.status != "success" || len(result.output) != maxOutput {
		t.Fatalf("noisy script: %s, size=%d", result.status, len(result.output))
	}
}

func TestTaskTimeout(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "escaped")
	result := runScript(Definition{Interpreter: "sh",
		Code: "printf ready\n(sleep 1; printf done > '" + marker + "') &\nwait\n"}, 250*time.Millisecond)
	if result.status != "timeout" || result.output != "ready" || result.exitCode != nil {
		t.Fatalf("timeout = %+v", result)
	}
	time.Sleep(time.Second)
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatal("timed-out subprocess survived", err)
	}
}
