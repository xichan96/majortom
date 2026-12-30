package policy

import (
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// DetectBlockingSleep reports whether command contains a top-level foreground
// `sleep` invocation, returning its duration argument for the hint message.
//
// Sleeps inside bounded wait constructs (`until ...; do sleep 2; done`,
// `while`, `for`, `if`) are allowed: they are the recommended way to wait for
// a condition without holding a turn open indefinitely. A background statement
// (`sleep 10 &`) is not blocking either.
func DetectBlockingSleep(command string) (duration string, ok bool) {
	if strings.TrimSpace(command) == "" {
		return "", false
	}
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "command")
	if err != nil {
		return "", false
	}
	for _, stmt := range file.Stmts {
		if d, blocked := stmtHasBlockingSleep(stmt); blocked {
			return d, true
		}
	}
	return "", false
}

func stmtHasBlockingSleep(stmt *syntax.Stmt) (string, bool) {
	if stmt == nil || stmt.Cmd == nil || stmt.Background {
		return "", false
	}
	switch c := stmt.Cmd.(type) {
	case *syntax.CallExpr:
		if len(c.Args) == 0 {
			return "", false
		}
		argv := make([]string, 0, len(c.Args))
		for _, w := range c.Args {
			v, ok := wordLiteral(w)
			if !ok {
				v = dynamicWord
			}
			argv = append(argv, v)
		}
		if commandName(argv[0]) != "sleep" {
			return "", false
		}
		for _, a := range argv[1:] {
			if strings.HasPrefix(a, "-") {
				continue
			}
			return a, true
		}
		return "", true
	case *syntax.BinaryCmd:
		if d, blocked := stmtHasBlockingSleep(c.X); blocked {
			return d, true
		}
		return stmtHasBlockingSleep(c.Y)
	case *syntax.Block:
		for _, s := range c.Stmts {
			if d, blocked := stmtHasBlockingSleep(s); blocked {
				return d, true
			}
		}
	case *syntax.Subshell:
		for _, s := range c.Stmts {
			if d, blocked := stmtHasBlockingSleep(s); blocked {
				return d, true
			}
		}
	}
	// UntilClause / WhileClause / ForClause / IfClause bodies are intentionally
	// not inspected: sleep inside them is a bounded wait, not a blocking sleep.
	return "", false
}

// dynamicWord stands in for a word that cannot be reduced to a literal
// (expansions, substitutions) when inspecting a command's argv.
const dynamicWord = "\x00dynamic"

// wordLiteral tries to reduce a word to a literal; returns false when it
// contains dynamic parts such as expansions.
func wordLiteral(word *syntax.Word) (string, bool) {
	if word == nil {
		return "", false
	}
	var b strings.Builder
	for _, part := range word.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, sub := range p.Parts {
				lit, ok := sub.(*syntax.Lit)
				if !ok {
					return "", false
				}
				b.WriteString(lit.Value)
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

// commandName normalizes absolute paths to their basename (/bin/sleep → sleep).
func commandName(name string) string {
	if strings.Contains(name, "/") {
		return filepath.Base(name)
	}
	return name
}
