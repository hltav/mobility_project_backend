// Package stopprofile holds optional Stop Progress timings for one request.
package stopprofile

import (
	"context"
	"time"
)

type key struct{}

type Profile struct {
	Milliseconds map[string]float64
	Counts       map[string]int
}

func Start(ctx context.Context) (context.Context, *Profile) {
	profile := &Profile{
		Milliseconds: make(map[string]float64),
		Counts:       make(map[string]int),
	}
	return context.WithValue(ctx, key{}, profile), profile
}

func From(ctx context.Context) *Profile {
	profile, _ := ctx.Value(key{}).(*Profile)
	return profile
}

func (p *Profile) Time(stage string) func() {
	if p == nil {
		return func() {}
	}
	start := time.Now()
	return func() { p.Milliseconds[stage] += Milliseconds(time.Since(start)) }
}

func (p *Profile) Count(name string, n int) {
	if p != nil {
		p.Counts[name] += n
	}
}

func Milliseconds(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
