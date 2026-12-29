package policy

import "testing"

func TestDetectBlockingSleep(t *testing.T) {
	cases := []struct {
		name, command, wantDuration string
		wantBlocked                 bool
	}{
		{"standalone", "sleep 100", "100", true},
		{"chained", "cd /repo && sleep 60 && make", "60", true},
		{"semicolon", "sleep 105; gh run view 123", "105", true},
		{"block", "{ sleep 10; echo done; }", "10", true},
		{"subshell", "(sleep 10)", "10", true},
		{"background", "sleep 10 &", "", false},
		{"until bounded", "until gh run view 1 --json status | grep -q completed; do sleep 5; done", "", false},
		{"while bounded", "while ! test -f done; do sleep 2; done", "", false},
		{"for bounded", "for i in 1 2 3; do sleep 1; done", "", false},
		{"if bounded", "if test -f x; then sleep 1; fi", "", false},
		{"not sleep", "echo sleep 100", "", false},
		{"parse error", "sleep 100 && (", "", false},
		{"empty", "   ", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, ok := DetectBlockingSleep(tc.command)
			if ok != tc.wantBlocked || (ok && d != tc.wantDuration) {
				t.Fatalf("DetectBlockingSleep(%q) = (%q,%v), want (%q,%v)", tc.command, d, ok, tc.wantDuration, tc.wantBlocked)
			}
		})
	}
}
