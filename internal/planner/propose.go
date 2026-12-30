package planner

import (
	"context"
	"fmt"
)

func Propose(ctx context.Context, l *LLM, inpt Input, schema map[string]any) ([]Block, error) {
	messages := BuildPrompt(inpt)
	estimatedTokens := EstimateTokens(messages)
	if estimatedTokens > TokenBudget {
		return nil, fmt.Errorf("%w: about %d tokens, budget is %d", ErrPromptTooLarge, estimatedTokens, TokenBudget)
	}

	resp, err := l.Complete(ctx, messages, schema)
	if err != nil {
		return nil, fmt.Errorf("propose plan: %w", err)
	}

	blocks, err := ParsePlan(resp, inpt.Now.Location())
	if err != nil {
		return nil, err
	}
	return blocks, nil
}
