package normalizer

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mobility_processor/internal/gtfs/parser"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func Emit(ctx context.Context, src, out string, opt parser.PrepareOptions, c config, e *edits) (err error) {
	if out == "" {
		return errors.New("--out must name a new directory")
	}
	src, err = filepath.Abs(src)
	if err != nil {
		return err
	}
	src, err = filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return err
	}
	out = filepath.Join(parent, filepath.Base(abs))
	rel, err := filepath.Rel(src, out)
	if err != nil {
		return err
	}
	if rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return errors.New("output inside source")
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	if err = os.Mkdir(out, 0700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(out)
		}
	}()
	stage := filepath.Join(out, ".staging")
	if err = os.Mkdir(stage, 0700); err != nil {
		return err
	}
	for _, ent := range entries {
		n := ent.Name()
		if !ent.Type().IsRegular() {
			return fmt.Errorf("unsupported nonregular input: %s", n)
		}
		a, b := filepath.Join(src, n), filepath.Join(stage, n)
		switch n {
		case "shapes.txt", "trips.txt", "stop_times.txt", "frequencies.txt":
			if err = rewrite(a, b, n, e); err != nil {
				return err
			}
		case "agency.txt", "calendar.txt", "calendar_dates.txt", "routes.txt", "stops.txt", "fare_rules.txt", "fare_attributes.txt", "feed_info.txt", "ope38-manifest.json":
			if err = copyFile(a, b); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unmodeled file %q: reference review required", n)
		}
	}
	sum, err := parser.Checksum(ctx, src)
	if err != nil {
		return err
	}
	if sum != c.Checksum {
		return fmt.Errorf("source changed during transformation: %w", parser.ErrChecksumMismatch)
	}
	checked, err := parser.Prepare(ctx, stage, opt)
	if err != nil {
		return err
	}
	defer checked.Close()
	manifest := struct {
		Config  config       `json:"configuration"`
		Method  string       `json:"transformation_method"`
		SHA     string       `json:"output_checksum_sha256"`
		Derived []derivation `json:"derived_patterns"`
	}{c, "experimental_ordered_vertex_partition_v1", checked.Checksum, e.derived}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(out, "manifest.json"), append(data, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(stage, filepath.Join(out, "gtfs"))
}
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
func rewrite(src, dst, name string, e *edits) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	err = writeCSV(in, out, name, e)
	return errors.Join(err, out.Close())
}
func writeCSV(in io.Reader, out io.Writer, name string, e *edits) error {
	r := csv.NewReader(in)
	w := csv.NewWriter(out)
	h, err := r.Read()
	if err != nil {
		return err
	}
	h[0] = strings.TrimPrefix(h[0], "\ufeff")
	tripCol := slices.Index(h, "trip_id")
	rows := e.rows[name]
	addHeadsign := name == "trips.txt" && !slices.Contains(h, "trip_headsign")
	if addHeadsign {
		h = append(h, "trip_headsign")
	}
	if err = w.Write(h); err != nil {
		return err
	}
	for {
		v, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if tripCol >= 0 && e.removed[v[tripCol]] {
			continue
		}
		if addHeadsign {
			v = append(v, "")
		}
		if err = w.Write(v); err != nil {
			return err
		}
	}
	for _, row := range rows {
		v := make([]string, len(h))
		for i, k := range h {
			v[i] = row[k]
		}
		if err = w.Write(v); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
