package run

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/app/agent/eval"
)

const evalUsage = `majortom eval - run agent-harness eval scenarios

Usage:
  majortom eval [options]

Options:
  --dir DIR                   also load scenarios from DIR (trusted input; scenario
                              files can execute workspace Bash commands)
  --name SUBSTR               only run scenarios whose name contains SUBSTR
  --tag TAG                   only run scenarios carrying TAG
  --live                      run live_only scenarios against the configured model
  --json                      print the report as JSON
  --report FILE               write the JSON report to FILE (atomic replace)
  --baseline FILE             diff against a previous JSON report and fail on regressions
  --timeout DURATION          per-scenario timeout (e.g. 30s; default 30s scripted, 5m live)
  --config FILE               config file for --live (default ~/.majortom/config.toml)
  --provider NAME             live provider override (openai|anthropic)
  --base-url URL              live base URL override
  --model NAME                live model override
  -h, --help                  show this help

Default mode is deterministic (scripted fake model, temp HOME/workspace, no API
key or network). Scenario files are executable input: only run trusted suites.
`

type evalFlags struct {
	dir        string
	name       string
	tag        string
	live       bool
	jsonOut    bool
	report     string
	baseline   string
	timeout    time.Duration
	configPath string
	provider   string
	baseURL    string
	model      string
	help       bool
}

func parseEvalFlags(args []string) (evalFlags, error) {
	var f evalFlags
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			return f, fmt.Errorf("unexpected argument %q (use --help for usage)", a)
		}
		name := a
		inline := ""
		if idx := strings.IndexByte(a, '='); idx >= 0 {
			name, inline = a[:idx], a[idx+1:]
		}
		var err error
		var v string
		switch name {
		case "-h", "--help":
			f.help = true
		case "--live":
			f.live = true
		case "--json":
			f.jsonOut = true
		case "--dir":
			if f.dir, err = takeEvalVal(&i, name, inline, args); err != nil {
				return f, err
			}
		case "--name":
			if f.name, err = takeEvalVal(&i, name, inline, args); err != nil {
				return f, err
			}
		case "--tag":
			if f.tag, err = takeEvalVal(&i, name, inline, args); err != nil {
				return f, err
			}
		case "--report":
			if f.report, err = takeEvalVal(&i, name, inline, args); err != nil {
				return f, err
			}
		case "--baseline":
			if f.baseline, err = takeEvalVal(&i, name, inline, args); err != nil {
				return f, err
			}
		case "--config":
			if f.configPath, err = takeEvalVal(&i, name, inline, args); err != nil {
				return f, err
			}
		case "--provider":
			if f.provider, err = takeEvalVal(&i, name, inline, args); err != nil {
				return f, err
			}
		case "--base-url":
			if f.baseURL, err = takeEvalVal(&i, name, inline, args); err != nil {
				return f, err
			}
		case "--model":
			if f.model, err = takeEvalVal(&i, name, inline, args); err != nil {
				return f, err
			}
		case "--timeout":
			if v, err = takeEvalVal(&i, name, inline, args); err != nil {
				return f, err
			}
			d, perr := time.ParseDuration(v)
			if perr != nil {
				if secs, serr := strconv.Atoi(v); serr == nil && secs > 0 {
					d, perr = time.Duration(secs)*time.Second, nil
				}
			}
			if perr != nil || d <= 0 {
				return f, fmt.Errorf("--timeout must be a positive duration (e.g. 30s)")
			}
			f.timeout = d
		default:
			return f, fmt.Errorf("unknown argument %q (use --help for usage)", a)
		}
	}
	return f, nil
}

func takeEvalVal(i *int, name, inline string, args []string) (string, error) {
	if inline != "" {
		return inline, nil
	}
	if *i+1 >= len(args) {
		return "", fmt.Errorf("%s requires a value", name)
	}
	*i++
	return args[*i], nil
}

// RunEval is the `majortom eval` subcommand entry point.
func RunEval(args []string) error {
	return runEval(args, os.Stdout)
}

func runEval(args []string, stdout io.Writer) error {
	f, err := parseEvalFlags(args)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(stdout, evalUsage)
		return nil
	}
	opts := eval.Options{
		Dir:     f.dir,
		Name:    f.name,
		Tag:     f.tag,
		Live:    f.live,
		Timeout: f.timeout,
	}
	if f.live {
		cfg, err := loadLiveEvalConfig(f)
		if err != nil {
			return err
		}
		opts.LiveConfig = &cfg
	}
	report, err := eval.Run(context.Background(), opts)
	if err != nil {
		return err
	}
	if f.jsonOut {
		out, err := eval.RenderJSON(report)
		if err != nil {
			return err
		}
		fmt.Fprint(stdout, out)
	} else {
		fmt.Fprint(stdout, eval.RenderText(report))
	}
	if f.report != "" {
		if err := eval.WriteReport(f.report, report); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
		if !f.jsonOut {
			fmt.Fprintf(stdout, "report written to %s\n", f.report)
		}
	}
	var regress bool
	if f.baseline != "" {
		base, err := eval.LoadReport(f.baseline)
		if err != nil {
			return fmt.Errorf("load baseline: %w", err)
		}
		cmp, err := eval.Compare(base, report)
		if err != nil {
			return fmt.Errorf("compare baseline: %w", err)
		}
		fmt.Fprint(stdout, eval.RenderComparison(cmp))
		regress = cmp.HasRegression()
	}
	if report.Summary.Failed > 0 {
		return fmt.Errorf("%d eval scenario(s) failed", report.Summary.Failed)
	}
	if regress {
		return fmt.Errorf("eval baseline regressions detected")
	}
	return nil
}

func loadLiveEvalConfig(f evalFlags) (agent.Config, error) {
	path := f.configPath
	if path == "" {
		path = agent.DefaultConfigPath()
	}
	cfg, err := agent.LoadConfig(path)
	if err != nil {
		return cfg, err
	}
	if f.provider != "" {
		cfg.Provider = strings.ToLower(strings.TrimSpace(f.provider))
	}
	if f.baseURL != "" {
		cfg.BaseURL = strings.TrimRight(f.baseURL, "/")
	}
	if f.model != "" {
		cfg.Model = f.model
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return cfg, fmt.Errorf("live eval needs a configured model (set model in %s or pass --model)", path)
	}
	if cfg.APIKey == "" {
		cfg.APIKey = agent.FallbackAPIKey(cfg.Provider)
	}
	return cfg, nil
}
