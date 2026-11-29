package gtfsstudio

import "testing"

func TestAnchorsUseAdjacentOccurrencesToRankRepeatedLocation(t *testing.T) {
	path := make([]vertex, 30)
	for i := range path {
		path[i] = vertex{Sequence: i, Lat: 1, Lng: 2}
	}
	prev := vertex{Lat: 1, Lng: 1}
	stop := vertex{Lat: 1, Lng: 1.1}
	next := vertex{Lat: 1, Lng: 1.2}
	path[3], path[14], path[15], path[16] = stop, prev, stop, next
	for i := range path {
		path[i].Sequence = i
	}
	got := anchors(path, prev, stop, next, 0)
	if len(got) < 2 || got[0].Sequence != 15 || got[0].Score >= got[1].Score {
		t.Fatalf("ordered neighbors did not distinguish repeated visits: %+v", got)
	}
}
