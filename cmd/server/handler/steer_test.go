package handler

import "testing"

func TestIsSteerableChat(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"continue with the tests", true},
		{"also check the logs", true},
		{"/dev/some prompt text", true},
		{"/Users/me/project", true},
		{"/help", false},
		{"/compact", false},
		{"@reviewer please look", false},
		{"!ls -la", false},
	}
	for _, tc := range cases {
		if got := isSteerableChat(tc.text); got != tc.want {
			t.Errorf("isSteerableChat(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}
