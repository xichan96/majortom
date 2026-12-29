package policy

import (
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
			v, ok := wordValue(w)
			if !ok {
				v = dynamicToken
			}
			argv = append(argv, v)
		}
		if commandBasename(argv[0]) != "sleep" {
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
