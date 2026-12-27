package store

import "testing"

func TestSessionPreviewFoldsSkillPrompt(t *testing.T) {
	expanded := "Follow the skill instructions below to complete the user's request.\n\n" +
		"<skill name=\"git-commit\">\n# Git Commit\n正文里可能有示例：User request: 不是真请求\n</skill>\n\n" +
		"Skill resource directory: /tmp/skills/git-commit\n\n" +
		"User request: 给这次改动写 commit message"
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain message", "检查 web-01 磁盘", "检查 web-01 磁盘"},
		{"skill with request", expanded, "/git-commit 给这次改动写 commit message"},
		{"skill without request", "<skill name=\"ops-cli\">\n正文\n</skill>", "/ops-cli"},
		{"legacy chinese request", "<skill name=\"ops-cli\">\n正文\n</skill>\n\n用户请求：查 web-01", "/ops-cli 查 web-01"},
		{"malformed marker", "提到 <skill name=\"x 但没有闭合", "提到 <skill name=\"x 但没有闭合"},
		{
			"input envelope with image",
			`Input: {"input":"","role":"user","parts":[{"text":"前端显示有点差 都是横线","type":"text"},{"image_data":{"data":"iVBORw0KGgo=","mime_type":"image/png"},"type":"image_data"}]}`,
			"前端显示有点差 都是横线",
		},
		{"input envelope malformed", "Input: {bad", "Input: {bad"},
		{
			"input envelope image only",
			`Input: {"input":"","role":"user","parts":[{"image_data":{"data":"iVBORw0KGgo=","mime_type":"image/png"},"type":"image_data"}]}`,
			"[image]",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sessionPreview(tc.in); got != tc.want {
				t.Fatalf("sessionPreview(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
