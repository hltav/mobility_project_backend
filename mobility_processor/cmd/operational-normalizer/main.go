// Offline experimental GTFS derivation. The CLI has no database or network client.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mobility_processor/internal/gtfs/parser"
	"os"
	"strings"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return errors.New("expected classify or generate")
	}
	f := flag.NewFlagSet(os.Args[1], flag.ContinueOnError)
	src := f.String("gtfs", "", "normalized GTFS directory")
	out := f.String("out", "", "new experimental output directory")
	cfg := f.String("config", "", "segmentation configuration")
	catalog := f.String("catalog", "", "text shadow JSON")
	decisions := f.String("decisions", "", "optional offline publication decisions JSON")
	mappings := f.String("confirmed", "", "offline confirmed mappings JSON")
	if err := f.Parse(os.Args[2:]); err != nil {
		return err
	}
	if *src == "" || (*catalog == "") || *mappings == "" {
		return errors.New("--gtfs, --catalog and --confirmed are required")
	}
	ctx := context.Background()
	opt := parser.PrepareOptions{MaxRows: 20000000, ChunkRows: 25000, MaxGroupRows: 100000}
	p, err := parser.Prepare(ctx, *src, opt)
	if err != nil {
		return err
	}
	defer p.Close()
	classes, err := classify(ctx, p, *catalog, *mappings)
	if err != nil {
		return err
	}
	if *decisions != "" {
		if err := attachDecisions(*decisions, classes); err != nil {
			return err
		}
	}
	switch os.Args[1] {
	case "classify":
		return json.NewEncoder(os.Stdout).Encode(classes)
	case "generate":
		var c config
		b, err := os.ReadFile(*cfg)
		if err != nil {
			return err
		}
		dec := json.NewDecoder(strings.NewReader(string(b)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			return err
		}
		if err := dec.Decode(new(any)); err != io.EOF {
			return errors.New("trailing configuration data")
		}
		if err := checkCatalog(c, classes, p); err != nil {
			return err
		}
		return generate(ctx, p, *src, *out, opt, c)
	default:
		return errors.New("expected classify or generate")
	}
}
