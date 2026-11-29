package main

import (
	"context"
	"mobility_processor/internal/gtfs/parser"
	"mobility_processor/internal/normalizer"
)

type config = normalizer.Config
type rule = normalizer.Rule
type segment = normalizer.Segment

func generate(ctx context.Context, p *parser.PreparedFeed, src, out string, opt parser.PrepareOptions, c config) error {
	e, err := normalizer.Plan(ctx, p, c)
	if err != nil {
		return err
	}
	return normalizer.Emit(ctx, src, out, opt, c, e)
}
