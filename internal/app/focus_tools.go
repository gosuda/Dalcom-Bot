package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"gosuda.org/dalbang/internal/port"
)

const (
	maxFocusGoalRunes = 400
	maxMicroStepRunes = 240
	minMicroSteps     = 1
	maxMicroSteps     = 7
	minStepMinutes    = 1
	maxStepMinutes    = 45
)

var focusTools = []tool{planMicroStepsTool, parkThoughtTool}

var planMicroStepsTool = typedTool[planMicroStepsArgs]{
	Name: "plan_micro_steps",
	Description: "Break an overwhelming goal into 1 to 7 calm, concrete micro-steps for executive-function support. " +
		"Each step starts with one small physical action, takes a few minutes, and optionally names a low-energy fallback. " +
		"Present the returned checklist without pressure or streak guilt, highlighting only the first step to start.",
	Effect: port.EffectRead,
	run:    planMicroSteps,
}

var parkThoughtTool = typedTool[parkThoughtArgs]{
	Name: "park_thought",
	Description: "Park a fleeting tangent, reminder, or side-idea into the bot's memory as a work_log entry so the person " +
		"can stay focused on their current step without losing the thought.",
	Effect: port.EffectWrite,
	run:    parkThought,
	describe: func(a parkThoughtArgs) (string, string) {
		return "Park a thought in the bot's memory", a.Thought
	},
	writesMemory: true,
}

var proposeParkedThoughtTool = func() typedTool[parkThoughtArgs] {
	t := parkThoughtTool
	t.writesMemory = false

	return t
}()

type microStepItem struct {
	Action            string `json:"action"`
	Minutes           int    `json:"minutes,omitempty"`
	LowEnergyFallback string `json:"low_energy_fallback,omitempty"`
}

type planMicroStepsArgs struct {
	Goal  string          `json:"goal"`
	Steps []microStepItem `json:"steps"`
}

func (planMicroStepsArgs) JSONSchema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"goal": {"type": "string", "maxLength": 400, "description": "The goal the person wants to make approachable."},
			"steps": {
				"type": "array",
				"minItems": 1,
				"maxItems": 7,
				"items": {
					"type": "object",
					"properties": {
						"action": {"type": "string", "maxLength": 240, "description": "One concrete, tiny action starting with a verb."},
						"minutes": {"type": "integer", "minimum": 1, "maximum": 45, "description": "Gentle time estimate in minutes."},
						"low_energy_fallback": {"type": "string", "maxLength": 240, "description": "Even smaller version for low-energy moments."}
					},
					"required": ["action"],
					"additionalProperties": false
				}
			}
		},
		"required": ["goal", "steps"],
		"additionalProperties": false
	}`)
}

func (a planMicroStepsArgs) Validate() error {
	goal := strings.TrimSpace(a.Goal)
	if goal == "" || utf8.RuneCountInString(goal) > maxFocusGoalRunes {
		return &port.InvalidError{Field: "goal", Reason: "must be 1 to 400 characters"}
	}

	if len(a.Steps) < minMicroSteps || len(a.Steps) > maxMicroSteps {
		return &port.InvalidError{Field: "steps", Reason: "must list 1 to 7 micro-steps"}
	}

	for _, step := range a.Steps {
		if err := validateMicroStep(step); err != nil {
			return err
		}
	}

	return nil
}

func validateMicroStep(step microStepItem) error {
	action := strings.TrimSpace(step.Action)
	if action == "" || utf8.RuneCountInString(action) > maxMicroStepRunes {
		return &port.InvalidError{Field: "steps.action", Reason: "must be 1 to 240 characters"}
	}

	if step.Minutes != 0 && (step.Minutes < minStepMinutes || step.Minutes > maxStepMinutes) {
		return &port.InvalidError{Field: "steps.minutes", Reason: "must be between 1 and 45 minutes"}
	}

	if utf8.RuneCountInString(strings.TrimSpace(step.LowEnergyFallback)) > maxMicroStepRunes {
		return &port.InvalidError{Field: "steps.low_energy_fallback", Reason: "must be at most 240 characters"}
	}

	return nil
}

func planMicroSteps(ctx context.Context, env *taskEnv, args planMicroStepsArgs) (toolResult, error) {
	goal, err := env.masked(ctx, strings.TrimSpace(args.Goal))
	if err != nil {
		return toolResult{}, err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Focus plan: %s\n", goal)

	for i, step := range args.Steps {
		line, err := formatMicroStep(ctx, env, i+1, step)
		if err != nil {
			return toolResult{}, err
		}

		b.WriteString(line)
	}

	return textResult(b.String()), nil
}

func formatMicroStep(ctx context.Context, env *taskEnv, index int, step microStepItem) (string, error) {
	action, err := env.masked(ctx, strings.TrimSpace(step.Action))
	if err != nil {
		return "", err
	}

	minutes := step.Minutes
	if minutes == 0 {
		minutes = 5
	}

	fallback := strings.TrimSpace(step.LowEnergyFallback)
	if fallback == "" {
		return fmt.Sprintf("- [ ] Step %d (~%dm): %s\n", index, minutes, action), nil
	}

	maskedFallback, err := env.masked(ctx, fallback)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("- [ ] Step %d (~%dm): %s (Low-energy option: %s)\n", index, minutes, action, maskedFallback), nil
}

type parkThoughtArgs struct {
	Thought string `json:"thought"`
	Context string `json:"context,omitempty"`
}

func (parkThoughtArgs) JSONSchema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"thought": {"type": "string", "maxLength": 700, "description": "The fleeting thought or reminder to hold safely."},
			"context": {"type": "string", "maxLength": 200, "description": "Optional note on what the person was working on."}
		},
		"required": ["thought"],
		"additionalProperties": false
	}`)
}

func (a parkThoughtArgs) Validate() error {
	thought := strings.TrimSpace(a.Thought)
	if thought == "" || utf8.RuneCountInString(thought) > 700 {
		return &port.InvalidError{Field: "thought", Reason: "must be 1 to 700 characters"}
	}

	if utf8.RuneCountInString(strings.TrimSpace(a.Context)) > 200 {
		return &port.InvalidError{Field: "context", Reason: "must be at most 200 characters"}
	}

	return port.MemoryInput{Kind: port.MemoryWorkLog, Text: a.memoryText()}.Validate()
}

func (a parkThoughtArgs) memoryText() string {
	thought := strings.TrimSpace(a.Thought)
	note := strings.TrimSpace(a.Context)

	if note == "" {
		return "[Parked thought] " + thought
	}

	return "[Parked thought · " + note + "] " + thought
}

func parkThought(ctx context.Context, env *taskEnv, args parkThoughtArgs) (toolResult, error) {
	return remember(ctx, env, rememberArgs{
		Kind: port.MemoryWorkLog,
		Text: args.memoryText(),
	})
}

func addFocusTools(tb *toolbox, b port.Bot) {
	if b.TeamBot != "" {
		tb.add(planMicroStepsTool)
		tb.add(proposeParkedThoughtTool)

		return
	}

	for _, t := range focusTools {
		tb.add(t)
	}
}
