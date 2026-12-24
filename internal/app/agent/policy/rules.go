package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// Rule is one exec policy rule.
//
// Pattern is a **prefix** of the command argv: the rule only constrains the first few tokens; later arguments are not matched.
// Match / NotMatch are load-time validation examples -- a broken rule fails when loaded instead of
// being discovered only after a dangerous command was approved in production (examples are tests).
type Rule struct {
	ID            string   `json:"id" yaml:"id"`
	Pattern       Pattern  `json:"pattern" yaml:"pattern"`
	Decision      Decision `json:"decision" yaml:"decision"`
	Justification string   `json:"justification,omitempty" yaml:"justification,omitempty"`
	Match         []string `json:"match,omitempty" yaml:"match,omitempty"`
	NotMatch      []string `json:"not_match,omitempty" yaml:"not_match,omitempty"`
	// ArgvRegex is optional: after the Pattern prefix matches, the regex must also match the whole normalized argv
	// (joined by spaces). Used for read-only rules where the prefix is allowed but the argument shape must be tight
	// (for example sed may only print by line range, never with -i / e / w).
	ArgvRegex string `json:"argv_regex,omitempty" yaml:"argv_regex,omitempty"`
	// Source is display-only: builtin (compiled in) / custom (management-side rules).
	Source string `json:"source,omitempty" yaml:"-"`
}

// Ruleset is the root node of a rule file. YAML and JSON share the same shape:
//
//	rules:
//	  - id: git-push
//	    pattern: ["git", "push"]
//	    decision: forbidden
type Ruleset struct {
	Rules []Rule `json:"rules" yaml:"rules"`
}

// Load parses a YAML or JSON rule file. Leading { or [ means JSON, anything else is YAML.
func Load(data []byte) (*Ruleset, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("policy: rules content is empty")
	}
	var rs Ruleset
	switch trimmed[0] {
	case '{':
		if err := json.Unmarshal(trimmed, &rs); err != nil {
			return nil, fmt.Errorf("policy: failed to parse JSON rules: %w", err)
		}
	case '[':
		// A top-level array of rules is accepted as well, for tests and one-off scripts.
		if err := json.Unmarshal(trimmed, &rs.Rules); err != nil {
			return nil, fmt.Errorf("policy: failed to parse JSON rule array: %w", err)
		}
	default:
		if err := yaml.Unmarshal(trimmed, &rs); err != nil {
			return nil, fmt.Errorf("policy: failed to parse YAML rules: %w", err)
		}
	}
	if err := rs.Validate(); err != nil {
		return nil, err
	}
	return &rs, nil
}

// LoadFile loads rules from a file.
func LoadFile(path string) (*Ruleset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("policy: failed to read rule file: %w", err)
	}
	rs, err := Load(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return rs, nil
}

// Validate checks the rules and their match/not_match examples.
func (rs *Ruleset) Validate() error {
	seen := make(map[string]struct{}, len(rs.Rules))
	for i := range rs.Rules {
		r := &rs.Rules[i]
		if strings.TrimSpace(r.ID) == "" {
			return fmt.Errorf("policy: rule #%d is missing an id", i+1)
		}
		if _, ok := seen[r.ID]; ok {
			return fmt.Errorf("policy: duplicate rule id: %s", r.ID)
		}
		seen[r.ID] = struct{}{}

		if len(r.Pattern) == 0 {
			return fmt.Errorf("policy: rule %s has an empty pattern", r.ID)
		}
		for _, elem := range r.Pattern {
			if len(elem.Alts) == 0 {
				return fmt.Errorf("policy: rule %s has an empty pattern element", r.ID)
			}
		}
		if r.Decision < DecisionAllow || r.Decision > DecisionForbidden {
			return fmt.Errorf("policy: rule %s has an invalid decision", r.ID)
		}

		if strings.TrimSpace(r.ArgvRegex) != "" {
			if _, err := regexp.Compile(r.ArgvRegex); err != nil {
				return fmt.Errorf("policy: rule %s has an invalid argv_regex: %w", r.ID, err)
			}
		}

		for j, cmd := range r.Match {
			matched, err := ruleMatchesCommand(r, cmd)
			if err != nil {
				return fmt.Errorf("policy: rule %s match[%d] cannot be parsed: %w", r.ID, j, err)
			}
			if !matched {
				return fmt.Errorf("policy: rule %s match[%d] did not match: %q", r.ID, j, cmd)
			}
		}
		for j, cmd := range r.NotMatch {
			matched, err := ruleMatchesCommand(r, cmd)
			if err != nil {
				return fmt.Errorf("policy: rule %s not_match[%d] cannot be parsed: %w", r.ID, j, err)
			}
			if matched {
				return fmt.Errorf("policy: rule %s not_match[%d] unexpectedly matched: %q", r.ID, j, cmd)
			}
		}
	}
	return nil
}

// ruleMatchesCommand reports whether the rule matches any simple command inside the example command.
func ruleMatchesCommand(r *Rule, cmd string) (bool, error) {
	argvs, err := commandArgvs(cmd)
	if err != nil {
		return false, err
	}
	for _, argv := range argvs {
		if r.matchesArgv(argv) {
			return true, nil
		}
	}
	return false, nil
}

// matchesArgv is the core of rule matching: absolute paths are normalized to their basename (/bin/ls → ls),
// then tokens are compared one by one using prefix semantics.
func (r *Rule) matchesArgv(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	normalized := make([]string, len(argv))
	copy(normalized, argv)
	normalized[0] = commandBasename(normalized[0])
	if !r.Pattern.Match(normalized) {
		return false
	}
	if strings.TrimSpace(r.ArgvRegex) != "" {
		ok, err := regexp.MatchString(r.ArgvRegex, strings.Join(normalized, " "))
		if err != nil || !ok {
			return false
		}
	}
	return true
}

// defaultRulesYAML holds the default rules (replacing the allowlist + blocklist in approval.go).
// They are written in YAML rather than Go structs so that the rule set itself goes through Load()'s
// parsing and match/not_match validation.
const defaultRulesYAML = `
rules:
  # ---------- read-only / non-executing commands ----------
  - id: read-only-commands
    pattern: [["ls", "cat", "head", "tail", "grep", "egrep", "rg", "wc",
               "sort", "uniq", "cut", "tr", "echo", "printf", "pwd", "date",
               "whoami", "hostname", "uname", "jq", "diff", "stat", "file",
               "du", "df", "free", "uptime", "ps", "id", "which", "test",
               "true", "false", "cd", "basename", "dirname", "realpath",
               "readlink", "md5", "md5sum", "sha1sum", "sha256sum", "shasum",
               "cksum", "seq", "sleep", "export", "unset"]]
    decision: allow
    justification: "read-only command with no side effects, does not execute external code"
    match: ["ls -la /tmp", "cat /tmp/x.json | jq .data", "cd /tmp && git status"]
    not_match: ["git push origin main", "rm -rf /tmp/x"]

  # ---------- sed read-only printing (strictly limited to a line range + p script) ----------
  # Never allow sed -i, sed -e '<script>', or the e/w commands in a sed script;
  # sed commands that do not match this rule fall through to the fail-closed "no matching rule" prompt.
  - id: sed-print-readonly
    pattern: ["sed", ["-n", "-nE", "-nr", "-En", "-rn", "--quiet", "--silent"]]
    argv_regex: '^sed (?:-[nEr]+|--quiet|--silent)(?: (?:-[nEr]+|--quiet|--silent))* [0-9]+(?:,[0-9]+)?p(?: [^-][^ ]*)+$'
    decision: allow
    justification: "sed only prints a line range of a file (no -i in-place edits and no e/w script commands)"
    match: ["sed -n 1,60p file.go", "sed -n '60,120p' file.go", "cd /tmp && sed -n 1,20p a.go"]
    not_match: ["sed -i 's/a/b/' file.go", "sed -n '1e id' file.go", "sed -n 1,5p file.go -i"]

  # ---------- common read-only operations (also auto-allowed in auto mode) ----------
  - id: git-readonly
    pattern: ["git", ["status", "diff", "log", "show", "blame", "rev-parse",
                      "ls-files", "describe", "shortlog", "whatchanged",
                      "grep", "cat-file"]]
    decision: allow
    justification: "read-only git command"
    match: ["git status", "git diff --staged", "git log --oneline"]

  - id: git-readonly-no-pager
    pattern: ["git", ["--no-pager", "-P"], ["status", "diff", "log", "show",
                                            "blame", "rev-parse", "ls-files",
                                            "describe", "shortlog", "grep", "cat-file"]]
    decision: allow
    justification: "read-only git command (explicit --no-pager)"
    match: ["git --no-pager diff --staged --stat"]

  - id: git-readonly-dir
    pattern: ["git", "-C", "*", ["status", "diff", "log", "show", "blame",
                                 "rev-parse", "ls-files", "describe", "shortlog", "grep", "cat-file"]]
    decision: allow
    justification: "read-only git command on a given directory"
    match: ["git -C /tmp log --oneline"]

  - id: git-readonly-branch
    pattern: ["git", "branch", ["-a", "-r", "-v", "-vv", "--list", "--show-current", "--contains", "--merged", "--no-merged"]]
    decision: allow
    justification: "list git branches"
    match: ["git branch -a", "git branch -vv"]

  - id: git-worktree-readonly
    pattern: ["git", "worktree", "list"]
    decision: allow
    justification: "list worktrees (read-only)"
    match: ["git worktree list"]

  - id: git-worktree-readonly-dir
    pattern: ["git", "-C", "*", "worktree", "list"]
    decision: allow
    justification: "list worktrees in a given directory (read-only)"
    match: ["git -C /tmp worktree list"]

  - id: systemctl-readonly
    pattern: ["systemctl", ["status", "is-active", "is-enabled", "is-failed", "list-units", "list-unit-files", "show", "cat"]]
    decision: allow
    justification: "query systemd status"
    match: ["systemctl status nginx"]

  - id: journalctl-readonly
    pattern: ["journalctl"]
    decision: allow
    justification: "query systemd logs"
    match: ["journalctl -u nginx -n 50"]

  - id: docker-readonly
    pattern: ["docker", ["ps", "logs", "inspect", "images", "stats", "info", "version", "top", "port", "diff"]]
    decision: allow
    justification: "read-only docker query"
    match: ["docker ps -a", "docker logs api"]

  - id: kubectl-readonly
    pattern: ["kubectl", ["get", "describe", "logs", "top", "version", "cluster-info", "explain", "api-resources", "api-versions"]]
    decision: allow
    justification: "read-only kubectl query"
    match: ["kubectl get pods -A"]

  - id: nginx-check
    pattern: ["nginx", ["-t", "-T", "-v", "-V"]]
    decision: allow
    justification: "check nginx configuration"
    match: ["nginx -t"]

  # ---------- explicitly forbidden ----------
  - id: git-push
    pattern: ["git", "push"]
    decision: allow
    justification: "git push is allowed (not blocked)"
    match: ["git push origin main"]
    not_match: ["git pull origin main"]

  - id: rm-recursive
    pattern: ["rm", ["-rf", "-fr", "-r", "-R", "-fR", "-Rf", "--recursive",
                     "--force", "-*r*", "-*R*", "-*f*"]]
    decision: prompt
    justification: "recursive delete is unrecoverable, requires manual confirmation"
    match: ["rm -rf /tmp/x"]
    not_match: ["rm /tmp/x"]

  - id: rm-root
    pattern: ["rm", ["-rf", "-fr", "-r", "-R", "-fR", "-Rf", "--recursive",
                     "--force", "-*r*", "-*R*", "-*f*"], ["/", "/*"]]
    decision: forbidden
    justification: "deleting the root directory"
    match: ["rm -rf /"]

  - id: shell-interpreters
    pattern: [["bash", "sh", "zsh", "dash", "ksh", "fish", "csh", "tcsh"]]
    decision: forbidden
    justification: "a shell interpreter is arbitrary code execution; run scripts through a dedicated skill/tool"
    match: ["bash -c 'id'"]

  - id: secret-dump
    pattern: [["env", "printenv"]]
    decision: forbidden
    justification: "would print JWT_SECRET / DB_PASSWORD / gateway keys"
    match: ["env"]
    not_match: ["echo env"]

  - id: sudo
    pattern: ["sudo"]
    decision: forbidden
    justification: "privilege escalation"
    match: ["sudo apt install x"]

  - id: shutdown
    pattern: [["shutdown", "reboot", "halt", "poweroff"]]
    decision: forbidden
    justification: "shutdown/reboot interrupts services"
    match: ["shutdown -h now"]

  - id: kill-init
    pattern: [["kill", "killall"], ["-9", "-KILL"], "1"]
    decision: forbidden
    justification: "kills the init process"
    match: ["kill -9 1"]

  - id: chmod-root
    pattern: ["chmod", "777", ["/", "/*"]]
    decision: forbidden
    justification: "makes the root directory world-writable"
    match: ["chmod 777 /"]

  - id: mkfs
    pattern: [["mkfs", "mkfs.*"]]
    decision: forbidden
    justification: "formats a disk"
    match: ["mkfs.ext4 /dev/sda"]

  # ---------- need manual confirmation (treated as denied in auto mode) ----------
  - id: git-global-options
    pattern: ["git", ["-c", "--exec-path", "--config-env"]]
    decision: prompt
    justification: "git global options can inject a pager/alias to run commands, requires manual confirmation"
    match: ["git -c core.pager=evil log"]

  - id: git-write
    pattern: ["git", ["add", "commit", "checkout", "switch", "restore", "reset",
                      "merge", "rebase", "cherry-pick", "revert", "clean", "rm",
                      "mv", "apply", "am", "pull", "fetch", "tag", "stash",
                      "notes", "submodule", "gc", "prune", "init", "clone"]]
    decision: prompt
    justification: "modifies the repository or talks to a remote, requires manual confirmation"
    match: ["git commit -m test", "git add ."]

  - id: git-worktree-write
    pattern: ["git", "worktree", ["add", "remove", "prune", "lock", "unlock", "move", "repair"]]
    decision: prompt
    justification: "modifies a worktree, requires manual confirmation"
    match: ["git worktree add /tmp/wt foo"]

  - id: remote-tools
    pattern: [["curl", "wget", "nc", "ncat", "socat", "ssh", "scp", "rsync", "ftp"]]
    decision: prompt
    justification: "reaches the network or a remote host"
    match: ["curl -s http://10.0.0.5/admin"]

  - id: code-interpreters
    pattern: [["python", "python2", "python3", "node", "nodejs", "perl", "ruby",
               "php", "lua", "Rscript", "java", "go", "cargo", "rustc"]]
    decision: prompt
    justification: "interpreter can execute arbitrary code"
    match: ["python3 /data/skills/x/collect.py", "node -e 'require(1)'"]

  - id: stream-editors
    pattern: [["awk", "find", "xargs", "make", "cmake"]]
    decision: prompt
    justification: "awk/find -exec/xargs can spawn child processes"
    match: ["ls /tmp | xargs rm", "find /tmp -exec rm {} +"]
    not_match: ["sed -n 1,5p file.go"]

  - id: shell-wrappers
    pattern: [["eval", "source", ".", "command", "builtin", "exec", "nohup", "nice", "time"]]
    decision: prompt
    justification: "a wrapper can run other commands indirectly"
    match: ["eval ls"]
`

var (
	defaultOnce  sync.Once
	defaultRules []Rule
	defaultErr   error
)

// DefaultRules returns the built-in rules (parsed once; a parse failure is a code bug, so it panics).
func DefaultRules() []Rule {
	defaultOnce.Do(func() {
		rs, err := Load([]byte(defaultRulesYAML))
		if err != nil {
			defaultErr = err
			return
		}
		for i := range rs.Rules {
			rs.Rules[i].Source = SourceBuiltin
		}
		defaultRules = rs.Rules
	})
	if defaultErr != nil {
		panic("policy: built-in rules are invalid: " + defaultErr.Error())
	}
	return defaultRules
}

// Source values: built-in rules come from code, custom rules come from the management table.
const (
	SourceBuiltin = "builtin"
	SourceCustom  = "custom"
)
