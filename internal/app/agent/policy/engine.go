package policy

import (
	cortexpolicy "github.com/xichan96/cortex/agent/policy"
)

// The command approval rule engine (rule/pattern/decision/eval + built-in
// rules) lives in cortex's agent/policy package. It is shared with the
// cortex session runtime so the host and the runtime evaluate commands the
// same way; this package only keeps the host-side approval layer built on top
// of it (ApprovalPolicy, ApprovalBridge, permission memory and UI prompts).
type (
	// Rule is one exec policy rule.
	Rule = cortexpolicy.Rule
	// Ruleset is the root node of a rule file.
	Ruleset = cortexpolicy.Ruleset
	// Pattern is a command prefix: matched token by token.
	Pattern = cortexpolicy.Pattern
	// PatternElem is one position in the command prefix.
	PatternElem = cortexpolicy.PatternElem
	// Decision is the severity of a command verdict.
	Decision = cortexpolicy.Decision
	// Engine evaluates a set of rules.
	Engine = cortexpolicy.Engine
	// EvalOptions is the evaluation context.
	EvalOptions = cortexpolicy.EvalOptions
	// Result is the full verdict for one command.
	Result = cortexpolicy.Result
	// RuleHit is one matched rule.
	RuleHit = cortexpolicy.RuleHit
)

const (
	DecisionAllow     = cortexpolicy.DecisionAllow
	DecisionPrompt    = cortexpolicy.DecisionPrompt
	DecisionForbidden = cortexpolicy.DecisionForbidden
)

const (
	SourceBuiltin = cortexpolicy.SourceBuiltin
	SourceCustom  = cortexpolicy.SourceCustom
)

// Load parses a YAML or JSON rule file.
func Load(data []byte) (*Ruleset, error) { return cortexpolicy.Load(data) }

// LoadFile loads rules from a file.
func LoadFile(path string) (*Ruleset, error) { return cortexpolicy.LoadFile(path) }

// DefaultRules returns the built-in rules.
func DefaultRules() []Rule { return cortexpolicy.DefaultRules() }

// NewEngine builds the evaluator.
func NewEngine(rules []Rule) *Engine { return cortexpolicy.NewEngine(rules) }

// NewElem builds a single-token pattern position.
func NewElem(tokens ...string) PatternElem { return cortexpolicy.NewElem(tokens...) }

// ParseDecision parses allow / prompt / forbidden.
func ParseDecision(s string) (Decision, error) { return cortexpolicy.ParseDecision(s) }

// MaxDecision merges two decisions: the stricter one wins.
func MaxDecision(a, b Decision) Decision { return cortexpolicy.MaxDecision(a, b) }
