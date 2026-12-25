package run

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/atotto/clipboard"
	cortexlogger "github.com/xichan96/cortex/pkg/logger"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/app/agent/telemetry"
	"github.com/xichan96/majortom/internal/di"
)

// Options holds the flags of the local CLI entry point.
type Options struct {
	Args   []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// InteractiveRunner starts the TUI on an interactive TTY; nil or --plain falls back to the plain-text REPL.
	InteractiveRunner InteractiveRunner
}

// InteractiveRunner starts the interactive UI (such as the TUI).
type InteractiveRunner func(ctx context.Context, rt *agent.Runtime) error

const opsUsage = `majortom - a local-first agent (CLI / TUI / Web)

Usage:
  majortom [options] [one-shot task]
  majortom init [--force]                   write a sample config to ~/.majortom/config.toml
  majortom config                           show the effective config (key masked)
  majortom notes [kind]                     list locally stored operational notes
  majortom trace [--turns N] [--session ID] show the tool-chain profile (latest 5 turns by default)
  majortom serve [--listen :8787]           start the web service
  majortom tui [--server URL] [--session ID] start the remote TUI client

Options:
  --provider openai|anthropic   model API (default from config, openai)
  --base-url URL                endpoint URL (defaults to the official OpenAI/Anthropic URL)
  --model NAME                  model name (required: config / --model / MAJORTOM_MODEL)
  --max-steps N                 max model-call steps per turn (default 0 = unlimited)
  --approval-mode MODE          approval mode: manual (default) or auto (allow+prompt run automatically, forbidden is denied)
  --config FILE                 config file (default ~/.majortom/config.toml)
  --data-dir DIR                data directory (default ~/.majortom)
  --yes                         auto-approve all mutating operations (use with care)
  --plain                       disable the TUI, use plain-text interactive mode
  -h, --help                    show help
  --version                     show version

Environment variables:
  MAJORTOM_PROVIDER / MAJORTOM_BASE_URL / MAJORTOM_API_KEY / MAJORTOM_MODEL
  MAJORTOM_CONFIG / MAJORTOM_DATA_DIR / MAJORTOM_HOME / MAJORTOM_LISTEN / MAJORTOM_SERVER
  MAJORTOM_SKILLS / MAJORTOM_ROLES / MAJORTOM_APPROVAL_MODE / MAJORTOM_APPROVAL_RULES
  MAJORTOM_TELEMETRY=off disables tool-chain tracing; MAJORTOM_TRUST_PROJECT=1 trusts the current project
  when MAJORTOM_API_KEY is unset it falls back to OPENAI_API_KEY or ANTHROPIC_API_KEY

Interactive commands (both TUI and --plain):
  /help                   show help
  @<role> [task]          switch role (roles live in ~/.majortom/agents/<name>.md)
  /roles                  list available roles
  /role [role]            show or switch the current role
  /skills                 list available skills (/<skill> <task> to invoke, or /skill <name> <task>)
  /model [model]          show or switch the current model (also /model <provider> <model>)
  /provider [name] [model] show or switch the API provider (openai / anthropic)
  /tools                  list available tools
  /policy                 show the approval policy and rules
  /mode [manual|auto]     show or switch the approval mode (auto runs allow/prompt automatically)
  /mouse [on|off]         toggle mouse capture (wheel scrolling; off restores native drag-select copy)
  /config                 show the current config (key masked)
  /usage                  show cumulative token usage
  /resume [index|session id] list or resume previous sessions
  /copy                   copy the last assistant reply to the clipboard
  /init                   analyze the project and generate/update project rules (.mjt/AGENTS.md)
  /cd [dir]               show or switch the working directory (relative paths resolve against it)
  /clear                  clear the current conversation context (notes are untouched)
  /notes                  list stored operational notes
  /trace                  show the previous turn's tool-chain profile (latency/concurrency/approval/storage)
  /exit                   quit

Skill directories (in priority order):
  $MAJORTOM_SKILLS → ./.majortom/skills → ./.claude/skills
  → ~/.majortom/skills → <configDir>/skills → ~/.claude/skills → skills/ next to the executable
  Each skill is a directory <name>/SKILL.md (may ship references/, scripts/, assets/ read by skill_read)
  Single-file skills: <dir>/<name>.md

Approval policy (allow/prompt/forbidden + AST evaluation + rule data):
  Custom rule files default to ~/.majortom/approval.yaml (or $MAJORTOM_APPROVAL_RULES);
  a rule with the same id overrides the built-in one; modes via --approval-mode / MAJORTOM_APPROVAL_MODE.

Role directories (in priority order; the same name overrides the built-in role):
  $MAJORTOM_ROLES → <configDir>/roles
  → ~/.majortom/agents → ~/.majortom/roles
  → ./.majortom/agents → ./.majortom/roles → ./.claude/agents → ./.claude/roles
  → ~/.claude/agents → ~/.claude/roles
  A custom role is <name>.md (frontmatter: name/description/model, body is the system prompt)
  Role config: ~/.majortom/agents/<name>.md (or ./.majortom/agents, .claude/agents)

majortom home (default ~/.majortom, override with MAJORTOM_HOME):
  config.toml   config file
  AGENTS.md     global rules (rules/*.md is also supported)
  skills/       user skills
  agents/       custom roles
  rules/        extra global rules
  hooks/        hook scripts
  hosts/        host profiles (role, services, paths, known pitfalls)
  runbooks/     reusable runbooks (steps, verification, rollback)
  incidents/    incident records (symptom, root cause, handling, outcome)
  corrections/  user correction records
  sessions/     session logs
`

type flags struct {
	config       string
	dataDir      string
	provider     string
	baseURL      string
	model        string
	maxSteps     int
	maxStepsSet  bool
	approvalMode string
	yes          bool
	plain        bool
	force        bool
	showHelp     bool
	showVer      bool
	traceTurns   int
	traceSession string
	traceFile    string
	traceJSON    bool
	positional   []string
}

func parseFlags(args []string) (flags, error) {
	f := flags{}
	take := func(i *int, name, inline string) (string, error) {
		if inline != "" {
			return inline, nil
		}
		if *i+1 >= len(args) {
			return "", fmt.Errorf("%s requires a value", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			f.positional = append(f.positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			f.positional = append(f.positional, a)
			continue
		}
		name := a
		inline := ""
		if idx := strings.IndexByte(a, '='); idx >= 0 {
			name = a[:idx]
			inline = a[idx+1:]
		}
		switch name {
		case "-h", "--help":
			f.showHelp = true
		case "--version":
			f.showVer = true
		case "--yes":
			f.yes = true
		case "--plain":
			f.plain = true
		case "--force":
			f.force = true
		case "--json":
			f.traceJSON = true
		case "--turns":
			v, err := take(&i, name, inline)
			if err != nil {
				return f, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				return f, errors.New("--turns must be a positive integer")
			}
			f.traceTurns = n
		case "--session":
			v, err := take(&i, name, inline)
			if err != nil {
				return f, err
			}
			f.traceSession = v
		case "--file":
			v, err := take(&i, name, inline)
			if err != nil {
				return f, err
			}
			f.traceFile = v
		case "--config":
			v, err := take(&i, name, inline)
			if err != nil {
				return f, err
			}
			f.config = v
		case "--data-dir":
			v, err := take(&i, name, inline)
			if err != nil {
				return f, err
			}
			f.dataDir = v
		case "--provider":
			v, err := take(&i, name, inline)
			if err != nil {
				return f, err
			}
			f.provider = v
		case "--base-url":
			v, err := take(&i, name, inline)
			if err != nil {
				return f, err
			}
			f.baseURL = v
		case "--model":
			v, err := take(&i, name, inline)
			if err != nil {
				return f, err
			}
			f.model = v
		case "--approval-mode":
			v, err := take(&i, name, inline)
			if err != nil {
				return f, err
			}
			f.approvalMode = v
		case "--max-steps":
			v, err := take(&i, name, inline)
			if err != nil {
				return f, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return f, errors.New("--max-steps must be a non-negative integer (0 = unlimited)")
			}
			f.maxSteps = n
			f.maxStepsSet = true
		default:
			return f, fmt.Errorf("unknown argument %q (use --help for usage)", a)
		}
	}
	return f, nil
}

// Main is the entry point for the local CLI / plain-text REPL.
func Main(opts Options) error {
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}

	f, err := parseFlags(opts.Args)
	if err != nil {
		return err
	}
	if f.showHelp {
		fmt.Fprint(opts.Stdout, opsUsage)
		return nil
	}
	if f.showVer {
		fmt.Fprintln(opts.Stdout, "majortom dev")
		return nil
	}

	if err := agent.EnsureMajortomHome(); err != nil {
		return fmt.Errorf("failed to initialize the ~/.majortom directory: %w", err)
	}
	configPath := f.config
	if configPath == "" {
		configPath = agent.DefaultConfigPath()
	}

	// Subcommands
	if len(f.positional) > 0 {
		switch f.positional[0] {
		case "init":
			return cmdInit(configPath, f, opts)
		case "config":
			return cmdConfig(configPath, f, opts)
		case "notes":
			return cmdNotes(configPath, f, opts)
		case "trace":
			return cmdTrace(configPath, f, opts)
		}
	}

	cfg, err := agent.LoadConfig(configPath)
	if err != nil {
		return err
	}
	applyFlagOverrides(&cfg, f)

	if cfg.APIKey == "" && (strings.Contains(cfg.BaseURL, "api.openai.com") || strings.Contains(cfg.BaseURL, "api.anthropic.com")) {
		fmt.Fprintln(opts.Stderr, "hint: no API key configured (set MAJORTOM_API_KEY or OPENAI_API_KEY / ANTHROPIC_API_KEY, or write it to config.toml)")
	}

	reader := bufio.NewReader(opts.Stdin)
	interactive := isTerminal(opts.Stdin)
	if interactive && !f.plain && opts.InteractiveRunner != nil {
		// About to enter the TUI: silence logging before assembling the runtime so logs do not break the terminal.
		cortexlogger.SetGlobalLogger(cortexlogger.NewLoggerWithConfig(&cortexlogger.LoggerConfig{Silent: true}))
	}
	prompt := &agent.CLIPrompt{
		In:          reader,
		Out:         opts.Stdout,
		Interactive: interactive,
		AutoApprove: f.yes,
	}
	workspaceDir, _ := os.Getwd()
	rt, err := di.BuildRuntime(di.Params{
		Config:     cfg,
		ConfigPath: configPath,
		Workspace:  workspaceDir,
		Approver:   prompt,
		Out:        opts.Stdout,
	})
	if err != nil {
		return fmt.Errorf("failed to initialize the runtime: %w", err)
	}
	defer rt.Close()
	store := rt.Store
	ag := rt.Agent

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// One-shot task mode
	if len(f.positional) > 0 {
		input := strings.Join(f.positional, " ")
		if roleName, rest, ok := agent.SplitRoleMention(input); ok {
			if err := rt.SetRole(roleName); err != nil {
				return err
			}
			if strings.TrimSpace(rest) == "" {
				return fmt.Errorf("role @%s is selected but no task was given", rt.ActiveRole)
			}
			input = rest
		}
		if expanded, _, ok := rt.ExpandSlash(input); ok {
			input = expanded
		}
		return ag.RunTurn(ctx, input)
	}

	// Interactive mode: prefer the TUI on a TTY
	if interactive && !f.plain && opts.InteractiveRunner != nil {
		return opts.InteractiveRunner(ctx, rt)
	}

	// Plain-text interactive mode
	fmt.Fprintf(opts.Stdout, "majortom agent\n  model: %s / %s\n  store: %s\n  type /help for commands, /exit to quit\n\n",
		cfg.Provider, cfg.Model, store.Dir)
	for {
		fmt.Fprint(opts.Stdout, "> ")
		line, rerr := reader.ReadString('\n')
		input := strings.TrimSpace(line)
		if input == "" {
			if rerr != nil {
				fmt.Fprintln(opts.Stdout)
				return nil
			}
			continue
		}
		if strings.HasPrefix(input, "@") {
			if roleName, rest, ok := agent.SplitRoleMention(input); ok {
				if err := rt.SetRole(roleName); err != nil {
					fmt.Fprintln(opts.Stderr, "error:", err)
					if rerr != nil {
						return nil
					}
					continue
				}
				fmt.Fprintf(opts.Stdout, "switched to role @%s\n", rt.ActiveRole)
				if strings.TrimSpace(rest) == "" {
					if rerr != nil {
						return nil
					}
					continue
				}
				input = rest
			}
		}
		if strings.HasPrefix(input, "/") && !strings.HasPrefix(input, "/dev") {
			cmdName, rest := agent.SplitSlashCommand(input)
			handled := true
			switch strings.ToLower(cmdName) {
			case "exit", "quit":
				return nil
			case "help":
				fmt.Fprint(opts.Stdout, opsUsage)
			case "clear":
				ag.ClearHistory()
				fmt.Fprintln(opts.Stdout, "The current conversation context was cleared.")
			case "init":
				if notice := rt.InitNotice(); notice != "" {
					fmt.Fprintln(opts.Stdout, notice)
				}
				if err := ag.RunTurn(ctx, rt.InitPrompt()); err != nil {
					if ctx.Err() != nil {
						fmt.Fprintln(opts.Stderr, "\nInterrupted.")
						return nil
					}
					fmt.Fprintln(opts.Stderr, "error:", err)
				}
				fmt.Fprintln(opts.Stdout)
			case "notes":
				notes, err := store.List("")
				if err != nil {
					fmt.Fprintln(opts.Stderr, "error:", err)
				} else {
					fmt.Fprint(opts.Stdout, agent.FormatNoteList(notes))
				}
			case "skills":
				skills := rt.RefreshSkills()
				fmt.Fprintln(opts.Stdout, agent.FormatSkillList(skills, rt.SkillDirs()))
			case "tools":
				fmt.Fprintln(opts.Stdout, rt.ToolSummary())
			case "policy":
				if rt.Policy == nil {
					fmt.Fprintln(opts.Stdout, "(approval policy disabled)")
				} else {
					fmt.Fprintln(opts.Stdout, rt.Policy.ExportRulesSummary())
				}
			case "mode":
				if rt.Policy == nil {
					fmt.Fprintln(opts.Stderr, "approval policy is disabled")
				} else if strings.TrimSpace(rest) == "" {
					fmt.Fprintf(opts.Stdout, "current approval mode: %s\nusage: /mode manual|auto\n", rt.Policy.Mode())
				} else {
					mode := strings.ToLower(strings.TrimSpace(rest))
					if mode != "manual" && mode != "auto" {
						fmt.Fprintf(opts.Stderr, "unknown approval mode %q (expected manual / auto)\n", rest)
					} else {
						rt.Policy.SetMode(mode)
						rt.Config.ApprovalMode = mode
						fmt.Fprintf(opts.Stdout, "approval mode switched to: %s\n", rt.Policy.Mode())
					}
				}
			case "roles":
				rt.RefreshRoles()
				fmt.Fprintln(opts.Stdout, agent.FormatRoleList(rt.Roles, rt.ActiveRole))
			case "role":
				if strings.TrimSpace(rest) == "" {
					r, ok := rt.ActiveRoleInfo()
					desc := ""
					if ok {
						desc = r.Description
					}
					fmt.Fprintf(opts.Stdout, "current role: @%s", rt.ActiveRole)
					if desc != "" {
						fmt.Fprintf(opts.Stdout, " — %s", desc)
					}
					fmt.Fprintln(opts.Stdout, "\nusage: /role <role>, or type @<role> <task>")
				} else if err := rt.SetRole(rest); err != nil {
					fmt.Fprintln(opts.Stderr, "error:", err)
				} else {
					fmt.Fprintf(opts.Stdout, "switched to role @%s\n", rt.ActiveRole)
				}
			case "config":
				fmt.Fprintln(opts.Stdout, rt.ConfigSummary())
			case "usage":
				fmt.Fprintln(opts.Stdout, ag.UsageSummary())
			case "trace":
				fmt.Fprintln(opts.Stdout, rt.TraceSummary())
			case "copy":
				var content string
				for i := len(ag.History) - 1; i >= 0; i-- {
					if ag.History[i].Role == "assistant" && strings.TrimSpace(ag.History[i].Content) != "" {
						content = ag.History[i].Content
						break
					}
				}
				if content == "" {
					fmt.Fprintln(opts.Stdout, "no assistant reply to copy.")
				} else if err := clipboard.WriteAll(content); err != nil {
					fmt.Fprintln(opts.Stderr, "copy failed:", err)
				} else {
					fmt.Fprintf(opts.Stdout, "copied the last assistant reply (%d chars) to the clipboard.\n", len([]rune(content)))
				}
			case "cd", "cwd":
				if strings.TrimSpace(rest) == "" {
					_, _ = fmt.Fprintf(opts.Stdout, "working directory: %s\nusage: /cd <dir>\n", rt.WorkspaceDir())
				} else if abs, err := rt.SetWorkspace(rest); err != nil {
					_, _ = fmt.Fprintln(opts.Stderr, "error:", err)
				} else {
					_, _ = fmt.Fprintf(opts.Stdout, "working directory switched to: %s\n", abs)
				}
			case "resume":
				if strings.TrimSpace(rest) == "" {
					fmt.Fprintln(opts.Stdout, agent.FormatSessionList(agent.ListSessions(store, 20), rt.SessionLog.ID()))
				} else {
					id, err := agent.ResolveSessionRef(store, rest)
					if err != nil {
						fmt.Fprintln(opts.Stderr, "error:", err)
					} else if data, err := rt.ResumeSession(id); err != nil {
						fmt.Fprintln(opts.Stderr, "error:", err)
					} else {
						fmt.Fprintf(opts.Stdout, "resumed session %s (%d messages)\n", data.ID, len(data.Messages))
					}
				}
			case "model":
				if strings.TrimSpace(rest) == "" {
					fmt.Fprintf(opts.Stdout, "current model: %s / %s\nusage: /model <model> or /model <provider> <model>\n", rt.Config.Provider, rt.Config.Model)
				} else {
					fields := strings.Fields(rest)
					var err error
					if len(fields) >= 2 {
						err = rt.SetProvider(fields[0], fields[1])
					} else {
						err = rt.SetModel(fields[0])
					}
					if err != nil {
						fmt.Fprintln(opts.Stderr, "error:", err)
					} else {
						fmt.Fprintf(opts.Stdout, "switched model to: %s / %s\n", rt.Config.Provider, rt.Config.Model)
					}
				}
			case "provider":
				if strings.TrimSpace(rest) == "" {
					fmt.Fprintf(opts.Stdout, "current provider: %s (%s)\nusage: /provider openai|anthropic [model]\n", rt.Config.Provider, rt.Config.BaseURL)
				} else {
					fields := strings.Fields(rest)
					model := ""
					if len(fields) >= 2 {
						model = fields[1]
					}
					if err := rt.SetProvider(fields[0], model); err != nil {
						fmt.Fprintln(opts.Stderr, "error:", err)
					} else {
						fmt.Fprintf(opts.Stdout, "switched provider to: %s (%s), model: %s\n", rt.Config.Provider, rt.Config.BaseURL, rt.Config.Model)
					}
				}
			default:
				handled = false
			}
			if handled {
				if rerr != nil {
					return nil
				}
				continue
			}
			if expanded, skillName, ok := rt.ExpandSlash(input); ok {
				fmt.Fprintf(opts.Stdout, "[skill] %s\n", skillName)
				input = expanded
			} else {
				fmt.Fprintf(opts.Stdout, "unknown command %q (see /help for commands, /skills for skills)\n", input)
				if rerr != nil {
					return nil
				}
				continue
			}
		}
		if err := ag.RunTurn(ctx, input); err != nil {
			if ctx.Err() != nil {
				fmt.Fprintln(opts.Stderr, "\nInterrupted.")
				return nil
			}
			fmt.Fprintln(opts.Stderr, "error:", err)
		}
		fmt.Fprintln(opts.Stdout)
		if rerr != nil {
			return nil
		}
	}
}

func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

func cmdInit(configPath string, f flags, opts Options) error {
	if _, err := os.Stat(configPath); err == nil && !f.force {
		return fmt.Errorf("config file already exists: %s (pass --force to overwrite)", configPath)
	}
	if err := os.MkdirAll(dirName(configPath), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(configPath, []byte(agent.SampleConfig()), 0o600); err != nil {
		return err
	}
	dataDir := f.dataDir
	if dataDir == "" {
		dataDir = agent.DefaultDataDir()
	}
	if _, err := agent.NewStore(dataDir); err != nil {
		return err
	}
	skillsDir := agent.DefaultSkillsDir()
	if err := os.MkdirAll(skillsDir, 0o700); err != nil {
		return err
	}
	rolesDir := agent.DefaultRolesDir()
	if err := os.MkdirAll(rolesDir, 0o700); err != nil {
		return err
	}
	fmt.Fprintf(opts.Stdout, "wrote the sample config: %s\ndata directory: %s\nskills directory: %s (one subdirectory per skill, containing SKILL.md)\nroles directory: %s (custom roles are <name>.md)\n\nNext steps:\n  1. edit %s and set provider / base_url / model / api_key (or use environment variables)\n  2. run majortom to enter interactive mode, or majortom \"check disk usage\"\n",
		configPath, dataDir, skillsDir, rolesDir, configPath)
	return nil
}

func dirName(path string) string {
	idx := strings.LastIndexAny(path, "/\\")
	if idx <= 0 {
		return "."
	}
	return path[:idx]
}

func maskKey(k string) string {
	if k == "" {
		return "(not configured)"
	}
	if len(k) <= 8 {
		return "****"
	}
	return k[:4] + "…" + fmt.Sprintf("(%d chars)", len(k))
}

func cmdConfig(configPath string, f flags, opts Options) error {
	cfg, err := agent.LoadConfig(configPath)
	if err != nil {
		return err
	}
	applyFlagOverrides(&cfg, f)
	fmt.Fprintf(opts.Stdout, "config:   %s\n", configPath)
	fmt.Fprintf(opts.Stdout, "provider: %s\n", cfg.Provider)
	fmt.Fprintf(opts.Stdout, "base_url: %s\n", cfg.BaseURL)
	fmt.Fprintf(opts.Stdout, "model:    %s\n", cfg.Model)
	fmt.Fprintf(opts.Stdout, "api_key:  %s\n", maskKey(cfg.APIKey))
	fmt.Fprintf(opts.Stdout, "max_steps: %s\n", formatMaxSteps(cfg.MaxSteps))
	fmt.Fprintf(opts.Stdout, "approval_mode: %s\n", cfg.ApprovalMode)
	fmt.Fprintf(opts.Stdout, "data_dir: %s\n", cfg.DataDir)
	return nil
}

func cmdTrace(configPath string, f flags, opts Options) error {
	cfg, err := agent.LoadConfig(configPath)
	if err != nil {
		return err
	}
	dataDir := cfg.DataDir
	if f.dataDir != "" {
		dataDir = f.dataDir
	}
	path := f.traceFile
	if path == "" {
		path = telemetry.PathForDataDir(dataDir)
	}
	events, err := telemetry.ReadEvents(path)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(opts.Stdout, "no trace file yet: %s (created automatically after one turn)\n", path)
			return nil
		}
		return err
	}
	turns := f.traceTurns
	if turns <= 0 {
		turns = 5
	}
	rep := telemetry.Aggregate(events, f.traceSession, turns)
	rep.Path = path
	if f.traceJSON {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(opts.Stdout, string(raw))
		return nil
	}
	fmt.Fprint(opts.Stdout, rep.Format())
	return nil
}

func cmdNotes(configPath string, f flags, opts Options) error {
	cfg, err := agent.LoadConfig(configPath)
	if err != nil {
		return err
	}
	dataDir := cfg.DataDir
	if f.dataDir != "" {
		dataDir = f.dataDir
	}
	store, err := agent.NewStore(dataDir)
	if err != nil {
		return err
	}
	kind := ""
	if len(f.positional) > 1 {
		kind = f.positional[1]
	}
	notes, err := store.List(kind)
	if err != nil {
		return err
	}
	fmt.Fprint(opts.Stdout, agent.FormatNoteList(notes))
	return nil
}

// applyFlagOverrides applies command-line flags over the config and falls back to environment variables for an empty key based on the final provider.
func applyFlagOverrides(cfg *agent.Config, f flags) {
	prevProvider := cfg.Provider
	if f.provider != "" {
		cfg.Provider = strings.ToLower(strings.TrimSpace(f.provider))
	}
	if f.baseURL != "" {
		cfg.BaseURL = strings.TrimRight(f.baseURL, "/")
	} else if cfg.Provider != prevProvider {
		switch cfg.Provider {
		case "anthropic":
			if cfg.BaseURL == "https://api.openai.com/v1" {
				cfg.BaseURL = "https://api.anthropic.com"
			}
		default:
			if cfg.BaseURL == "https://api.anthropic.com" {
				cfg.BaseURL = "https://api.openai.com/v1"
			}
		}
	}
	if f.model != "" {
		cfg.Model = f.model
	}
	if f.maxStepsSet {
		cfg.MaxSteps = f.maxSteps
	}
	if f.approvalMode != "" {
		cfg.ApprovalMode = f.approvalMode
	}
	if f.dataDir != "" {
		cfg.DataDir = f.dataDir
	}
	if cfg.APIKey == "" {
		cfg.APIKey = agent.FallbackAPIKey(cfg.Provider)
	}
}

// formatMaxSteps reports the per-turn model-call budget; <= 0 means unlimited.
func formatMaxSteps(n int) string {
	if n <= 0 {
		return "unlimited (0)"
	}
	return strconv.Itoa(n)
}
