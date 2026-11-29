package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mobility_processor/internal/sptrans"
)

func main() {
	var options collectionOptions
	flag.DurationVar(&options.duration, "duration", 5*time.Minute, "collection window")
	flag.DurationVar(&options.interval, "interval", 30*time.Second, "wait between successive collection attempts")
	flag.IntVar(&options.maxRequests, "max-requests", 10, "maximum global position requests")
	input := flag.String("geography-report", "", "required geography NDJSON report")
	output := flag.String("output", "", "required path for a new NDJSON file")
	lineIDs := flag.String("line-ids", "", "optional comma-separated eligible operational line IDs")
	maxBytes := flag.Int64("max-response-bytes", sptrans.DefaultGlobalPositionBytes, "maximum decoded HTTP response bytes")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, options, *input, *output, *lineIDs, *maxBytes); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, options collectionOptions, input, output, ids string, maxBytes int64) error {
	if options.duration <= 0 || options.interval <= 0 || options.maxRequests <= 0 ||
		input == "" || output == "" || maxBytes <= 0 || maxBytes > sptrans.MaxGlobalPositionBytes {
		return errors.New("provide --geography-report, --output and valid positive collection limits")
	}
	token := os.Getenv("SPTRANS_API_TOKEN")
	if token == "" {
		return errors.New("SPTRANS_API_TOKEN is required")
	}
	report, err := os.Open(input)
	if err != nil {
		return fmt.Errorf("open geography report: %w", err)
	}
	eligible, err := readEligible(report, ids)
	closeErr := report.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return err
	}
	client, err := sptrans.NewGlobalPositionClient(token)
	if err != nil {
		return errors.New("create SPTrans client")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return errors.New("create collection run ID")
	}
	file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("create new GPS report: %w", err)
	}
	err = collect(ctx, options, eligible, hex.EncodeToString(id[:]), file, func(ctx context.Context) (*sptrans.GlobalPositionSnapshot, error) {
		return client.GetGlobalPositions(ctx, maxBytes)
	})
	return errors.Join(err, file.Close())
}
