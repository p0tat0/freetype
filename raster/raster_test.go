// Copyright 2026 The Freetype-Go Authors. All rights reserved.
// Use of this source code is governed by your choice of either the
// FreeType License or the GNU General Public License version 2 (or
// any later version), both of which can be found in the LICENSE file.

package raster

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math/bits"
	"math/rand"
	"reflect"
	"testing"

	"golang.org/x/image/math/fixed"
)

// spansOf returns the spans r paints.
func spansOf(r *Rasterizer) []Span {
	var spans []Span
	r.Rasterize(PainterFunc(func(ss []Span, _ bool) {
		spans = append(spans, ss...)
	}))
	return spans
}

// randomPoint returns a point on or somewhat off a picture of the size given.
func randomPoint(rng *rand.Rand, width, height int) fixed.Point26_6 {
	across := func(size int) fixed.Int26_6 {
		reach := 64 * (size + 16)
		return fixed.Int26_6(rng.Intn(reach) - 64*8)
	}
	return fixed.Point26_6{X: across(width), Y: across(height)}
}

// randomPath returns a closed path of n segments: lines, some of them level
// or upright, and curves, which are cubic too unless the path is for a
// stroke.
func randomPath(rng *rand.Rand, width, height, n int, forStroke bool) Path {
	var p Path
	start := randomPoint(rng, width, height)
	p.Start(start)
	at := start
	for range n {
		to := randomPoint(rng, width, height)
		kind := rng.Intn(8)
		if kind == 3 && forStroke {
			kind = 2
		}
		switch kind {
		case 0:
			to.X = at.X
			p.Add1(to)
		case 1:
			to.Y = at.Y
			p.Add1(to)
		case 2:
			p.Add2(randomPoint(rng, width, height), to)
		case 3:
			p.Add3(randomPoint(rng, width, height), randomPoint(rng, width, height), to)
		default:
			p.Add1(to)
		}
		at = to
	}
	p.Add1(start)
	return p
}

// zigzag returns a path of n steps across a picture, each from its top to
// its bottom or back.
func zigzag(width, height, n int) Path {
	var p Path
	for i := 0; i <= n; i++ {
		pt := fixed.Point26_6{X: fixed.Int26_6(64 * width * i / n), Y: 64}
		if i%2 == 1 {
			pt.Y = fixed.Int26_6(64 * (height - 1))
		}
		if i == 0 {
			p.Start(pt)
		} else {
			p.Add1(pt)
		}
	}
	return p
}

// shapes adds the shapes of a seed to r one after the other, and returns a
// digest of the spans of them all.
func shapes(r *Rasterizer, seed int64, width, height int) string {
	rng := rand.New(rand.NewSource(seed))
	digest := sha256.New()
	for n := range 40 {
		r.Clear()
		r.UseNonZeroWinding = n%2 == 0
		path := randomPath(rng, width, height, 1+rng.Intn(40), n%3 == 0)
		if n%3 == 0 {
			r.AddStroke(path, fixed.Int26_6(1+rng.Intn(64*12)), nil, RoundJoiner)
		} else {
			r.AddPath(path)
		}
		for _, s := range spansOf(r) {
			_ = binary.Write(digest, binary.LittleEndian, [4]int64{int64(s.Y), int64(s.X0), int64(s.X1), int64(s.Alpha)})
		}
	}
	return hex.EncodeToString(digest.Sum(nil))[:16]
}

// The spans of shapes drawn at random are those of the rasterizer that
// walked the list of a row to find a cell: the digests are of its spans.
func TestSpansOfRandomShapes(t *testing.T) {
	for _, tt := range []struct {
		seed          int64
		width, height int
		want          string
	}{
		{1, 1, 1, "b5396a5447964b25"},
		{2, 7, 5, "de3a7b6ba9beaebf"},
		{3, 62, 64, "a4f2825cf9406183"},
		{4, 63, 9, "5458d0e45f5eb1ae"},
		{5, 64, 30, "e7d45e21746dbc60"},
		{6, 126, 40, "73fe3f506fbaf7d9"},
		{7, 300, 200, "a41d9f25c17b0dfc"},
		{8, 576, 343, "7c2f3fcf58eb4b0b"},
		{9, 5, 400, "2f5eb381ff7f0bf4"},
		{10, 1000, 3, "f0a18bc5b2364653"},
	} {
		if got := shapes(NewRasterizer(tt.width, tt.height), tt.seed, tt.width, tt.height); got != tt.want {
			t.Errorf("seed %d on %d by %d: the spans have the digest %s, want %s", tt.seed, tt.width, tt.height, got, tt.want)
		}
	}
}

// A dense shape: every cell of every row is found again and again.
func TestSpansOfAZigzag(t *testing.T) {
	const want = "b9be78fa45457ab5"
	r := NewRasterizer(576, 343)
	r.UseNonZeroWinding = true
	r.AddStroke(zigzag(576, 343, 4000), 128, nil, RoundJoiner)
	digest := sha256.New()
	for _, s := range spansOf(r) {
		_ = binary.Write(digest, binary.LittleEndian, [4]int64{int64(s.Y), int64(s.X0), int64(s.X1), int64(s.Alpha)})
	}
	if got := hex.EncodeToString(digest.Sum(nil))[:16]; got != want {
		t.Errorf("the spans have the digest %s, want %s", got, want)
	}
}

// checkRows fails unless the list of every row is in order of xi, with one
// cell for an xi, and the places say what the lists say.
func checkRows(t *testing.T, r *Rasterizer) {
	t.Helper()
	listed := 0
	for yi, c := range r.cellIndex {
		last, cells := -2, 0
		for ; c != -1; c = r.cell[c].next {
			xi := r.cell[c].xi
			if xi <= last || xi < -1 || xi > r.width {
				t.Fatalf("row %d: a cell at %d follows one at %d", yi, xi, last)
			}
			place := xi + 1
			if at := r.cellAt[yi*r.stride+place]; int(at) != c {
				t.Fatalf("row %d: the place of %d has the cell %d, the list has %d", yi, xi, at, c)
			}
			if r.taken[yi*r.rowWords+place/64]&(1<<uint(place%64)) == 0 {
				t.Fatalf("row %d: the place of %d is not taken", yi, xi)
			}
			last = xi
			cells++
		}
		taken := 0
		for _, word := range r.taken[yi*r.rowWords : (yi+1)*r.rowWords] {
			taken += bits.OnesCount64(word)
		}
		if taken != cells {
			t.Fatalf("row %d: %d places are taken for %d cells", yi, taken, cells)
		}
		listed += cells
	}
	if listed != len(r.cell) {
		t.Fatalf("%d cells are in the lists of %d", listed, len(r.cell))
	}
	placed := 0
	for _, at := range r.cellAt {
		if at != -1 {
			placed++
		}
	}
	if placed != len(r.cell) {
		t.Fatalf("%d places have a cell, of %d cells", placed, len(r.cell))
	}
}

func TestRowsStayInOrder(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for _, size := range [][2]int{{1, 1}, {7, 5}, {62, 64}, {63, 9}, {64, 30}, {126, 40}, {200, 120}} {
		r := NewRasterizer(size[0], size[1])
		checkRows(t, r)
		for range 30 {
			r.Clear()
			checkRows(t, r)
			r.AddPath(randomPath(rng, size[0], size[1], 1+rng.Intn(60), false))
			r.saveCell()
			checkRows(t, r)
		}
	}
}

// A rasterizer that has drawn other shapes, or had other bounds, paints a
// shape as a new one does.
func TestAfterOtherShapesAndBounds(t *testing.T) {
	rng := rand.New(rand.NewSource(12))
	used := NewRasterizer(90, 70)
	for _, size := range [][2]int{{90, 70}, {30, 20}, {30, 200}, {300, 20}, {0, 0}, {64, 64}, {62, 3}, {200, 150}, {200, 150}} {
		used.AddPath(randomPath(rng, 300, 200, 50, false))
		used.SetBounds(size[0], size[1])
		checkRows(t, used)
		for range 3 {
			path := randomPath(rng, size[0], size[1], 30, false)
			used.Clear()
			used.AddPath(path)
			fresh := NewRasterizer(size[0], size[1])
			fresh.AddPath(path)
			if got, want := spansOf(used), spansOf(fresh); !reflect.DeepEqual(got, want) {
				t.Fatalf("%d by %d: a used rasterizer paints %d spans, a new one %d, or other ones", size[0], size[1], len(got), len(want))
			}
		}
	}
}

// A shape over the whole picture and beyond it on every side paints every
// pixel in full.
func TestBeyondThePicture(t *testing.T) {
	const width, height = 70, 9
	r := NewRasterizer(width, height)
	var p Path
	p.Start(fixed.Point26_6{X: -64 * 200, Y: -64 * 200})
	p.Add1(fixed.Point26_6{X: 64 * 300, Y: -64 * 200})
	p.Add1(fixed.Point26_6{X: 64 * 300, Y: 64 * 300})
	p.Add1(fixed.Point26_6{X: -64 * 200, Y: 64 * 300})
	p.Add1(fixed.Point26_6{X: -64 * 200, Y: -64 * 200})
	r.AddPath(p)
	checkRows(t, r)
	spans := spansOf(r)
	if len(spans) != height {
		t.Fatalf("%d spans, want one a row", len(spans))
	}
	for yi, s := range spans {
		if want := (Span{Y: yi, X0: 0, X1: width, Alpha: 0xffff}); s != want {
			t.Errorf("row %d: the span %v, want %v", yi, s, want)
		}
	}
}

// A rasterizer without bounds takes a path and paints nothing.
func TestWithoutBounds(t *testing.T) {
	var r Rasterizer
	r.AddPath(zigzag(50, 50, 10))
	r.Clear()
	r.AddPath(zigzag(50, 50, 10))
	if spans := spansOf(&r); len(spans) != 0 {
		t.Errorf("the spans %v, want none", spans)
	}
}

// A line of thousands of steps, each across every row of the picture.
func BenchmarkZigzag(b *testing.B) {
	path := zigzag(576, 343, 4000)
	r := NewRasterizer(576, 343)
	r.UseNonZeroWinding = true
	for b.Loop() {
		r.Clear()
		r.AddStroke(path, 128, nil, RoundJoiner)
		r.Rasterize(PainterFunc(func([]Span, bool) {}))
	}
}

// Many small shapes: what clearing and painting cost a shape.
func BenchmarkSmallShapes(b *testing.B) {
	var square Path
	square.Start(fixed.Point26_6{X: 64 * 100, Y: 64 * 100})
	square.Add1(fixed.Point26_6{X: 64 * 103, Y: 64 * 100})
	square.Add1(fixed.Point26_6{X: 64 * 103, Y: 64 * 103})
	square.Add1(fixed.Point26_6{X: 64 * 100, Y: 64 * 103})
	square.Add1(fixed.Point26_6{X: 64 * 100, Y: 64 * 100})
	r := NewRasterizer(576, 343)
	for b.Loop() {
		r.Clear()
		r.AddPath(square)
		r.Rasterize(PainterFunc(func([]Span, bool) {}))
	}
}
