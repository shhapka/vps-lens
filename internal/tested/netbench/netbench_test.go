package netbench

import (
	"strings"
	"testing"
)

func TestMirrorsSane(t *testing.T) {
	ids := map[string]bool{}
	regions := map[string]int{}
	for _, m := range Mirrors {
		if ids[m.ID] {
			t.Fatalf("duplicate id %s", m.ID)
		}
		ids[m.ID] = true
		if m.Host == "" || m.DL == "" || m.Loc == "" || m.City == "" || m.Region == "" {
			t.Fatalf("incomplete mirror %+v", m)
		}
		if !strings.Contains(m.DL, m.Host) {
			t.Fatalf("%s: DL host mismatch", m.ID)
		}
		regions[m.Region]++
	}
	for _, r := range []string{"RU", "EU", "US", "AS"} {
		if regions[r] == 0 {
			t.Fatalf("no mirrors in %s", r)
		}
	}
}

func TestPickSpeedTargets(t *testing.T) {
	ts := []Target{
		{ID: "waw1", Loc: "WAW", Region: "EU", DL: "x", UL: "y"},
		{ID: "waw2", Loc: "WAW", Region: "EU", DL: "x", UL: "y"},
		{ID: "msk", Loc: "MSK", Region: "RU", DL: "x"},
		{ID: "cf", Loc: "CF", Region: "ANY", DL: "x", UL: "y", Anycast: true},
		{ID: "dead", Loc: "SIN", Region: "AS", DL: "x"},
	}
	idle := map[string]float64{"waw1": 3, "waw2": 4, "msk": 50, "cf": 2}
	dl, ul := PickSpeedTargets(ts, idle, true)
	if len(dl) != 4 || len(ul) != 3 {
		t.Fatalf("full dl=%v ul=%v", dl, ul)
	}
	dl, ul = PickSpeedTargets(ts, idle, false)
	if len(dl) != 2 || dl[0].ID != "waw1" || dl[1].ID != "msk" || len(ul) != 1 {
		t.Fatalf("quick dl=%v ul=%v", dl, ul)
	}
}

func TestNearestAndBloat(t *testing.T) {
	ts := []Target{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	ps := []Ping{{ID: "a", Recv: 1, P50: 30}, {ID: "b", Recv: 0}, {ID: "c", Recv: 3, P50: 5}}
	n := Nearest(ts, ps)
	if n[0].ID != "c" || n[1].ID != "a" || n[2].ID != "b" {
		t.Fatalf("%v", n)
	}
	if BloatGrade(1) != "A+" || BloatGrade(1000) != "F" {
		t.Fatal("bloat grade")
	}
}
