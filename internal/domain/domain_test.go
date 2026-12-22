package domain

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func laminate() (*index, Job) {
	x := &index{films: map[int64]Film{
		1: {Thickness: 12, Density: 1.4},  // PET, 16.8 g/m2
		2: {Thickness: 50, Density: 0.92}, // PE, 46 g/m2
		3: {Thickness: 7, Density: 2.7},   // foil, 18.9 g/m2
	}}
	return x, Job{Films: []int64{1, 2}, Printed: true, Ink: 1.2, Adhesive: 1.8, WebWidth: 1020, Lanes: 4, ReelWidth: 250}
}

func TestStructure(t *testing.T) {
	x, j := laminate()
	if got := x.gsm(j, Print); !near(got, 18) {
		t.Errorf("printed web: %g g/m2, want 18", got)
	}
	if got := x.gsm(j, Slit); !near(got, 65.8) {
		t.Errorf("laminate: %g g/m2, want 65.8", got)
	}
	j.Films = []int64{1, 3, 2}
	if got := x.gsm(j, Lam1); !near(got, 38.7) {
		t.Errorf("first lamination: %g g/m2, want 38.7", got)
	}
	if got := x.gsm(j, Lam2); !near(got, 86.5) {
		t.Errorf("second lamination: %g g/m2, want 86.5", got)
	}
	if got := j.Steps(); !reflect.DeepEqual(got, []string{Print, Lam1, Lam2, Slit}) {
		t.Errorf("steps %v", got)
	}
	if j.Before(Lam2) != Lam1 || j.Before(Print) != "" || j.SecondFilm(Lam2) != 2 || j.SecondFilm(Lam1) != 3 {
		t.Error("wrong order of steps or films")
	}
	if got := j.Trim(); got != 20 {
		t.Errorf("trim %g mm, want 20", got)
	}
}

func TestLengthAndWaste(t *testing.T) {
	// 1000 kg of 65.8 g/m2 on 4 x 250 mm are 15197.57 m.
	m := Length(1000, 1000, 65.8)
	if !near(m, 15197.57) || !near(Weight(m, 1000, 65.8), 1000) {
		t.Errorf("got %g m", m)
	}
	n := Norm{Setup: 300, Waste: 3}
	if got := n.Before(9700); got != 10300 {
		t.Errorf("got %g m, want 9700 / 0.97 + 300 = 10300", got)
	}
}

func TestBalance(t *testing.T) {
	r := Run{
		Loads:  []Load{{Unwind: 1, Metres: 6000, Off: true}, {Unwind: 1, Metres: 6000, Rest: 1500, Off: true}, {Unwind: 2, Metres: 12000, Rest: 1000, Off: true}},
		Outs:   []Out{{Metres: 5000}, {Metres: 5000}},
		Wastes: []Waste{{Metres: 400}},
	}
	if r.Taken(1) != 10500 || r.Taken(2) != 11000 || r.Gap() != 100 {
		t.Errorf("taken %g and %g, gap %g", r.Taken(1), r.Taken(2), r.Gap())
	}
	if err := room(&r, 100); err != nil {
		t.Errorf("the rest of the web was refused: %v", err)
	}
	if room(&r, 400) == nil {
		t.Error("more web than was loaded was accepted")
	}
}

func TestTrace(t *testing.T) {
	x := &index{reels: map[int64]Reel{}}
	for id, parents := range map[int64][]int64{1: nil, 2: nil, 3: {1}, 4: {1, 2}, 5: {3, 4}, 6: {4}} {
		r := Reel{Parents: parents}
		r.ID = id
		x.reels[id] = r
	}
	if got := x.forward(2); !reflect.DeepEqual(got, []int64{4, 5, 6}) {
		t.Errorf("forward from 2: %v", got)
	}
	if got := x.back(5); !reflect.DeepEqual(got, []int64{3, 4, 1, 2}) {
		t.Errorf("back from 5: %v", got)
	}
}

func TestCuring(t *testing.T) {
	_, j := laminate()
	j.CureHours = 24
	v := ReelView{Job: j, Reel: Reel{Step: Lam1}}
	v.CreatedAt = time.Now().Add(-23 * time.Hour)
	if !v.Curing() {
		t.Error("ready after 23 of 24 hours")
	}
	v.CreatedAt = time.Now().Add(-25 * time.Hour)
	if v.Curing() {
		t.Error("still curing after 25 of 24 hours")
	}
	v.Step, v.CreatedAt = Print, time.Now()
	if v.Curing() {
		t.Error("a printed reel does not cure")
	}
}

// Every Code 39 character has 5 bars and 4 spaces, 3 of these 9 are wide.
func TestCode39(t *testing.T) {
	seen := map[string]rune{}
	for r, p := range code39 {
		if len(p) != 12 || seen[p] != 0 {
			t.Errorf("%c: wrong length or same pattern as %c", r, seen[p])
		}
		seen[p] = r
		elements, wide := 1, 0
		for i := 1; i < len(p); i++ {
			if p[i] != p[i-1] {
				elements++
			} else {
				wide++
			}
		}
		if elements != 9 || wide != 3 || p[0] != '1' || p[11] != '1' {
			t.Errorf("%c: %d elements, %d wide", r, elements, wide)
		}
	}
	b := Encode("F1")
	if len(b.Bars) != 4*5 || b.Width != 4*13-1+20 {
		t.Errorf("%d bars, width %d", len(b.Bars), b.Width)
	}
	if len(Encode("a b").Bars) != 0 {
		t.Error("lower case was encoded")
	}
}
