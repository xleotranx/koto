package panel

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestFitBounds(t *testing.T) {
	area := mygo.Rectangle{X: -1440, Y: 28, Width: 1440, Height: 850}
	for _, tc := range []struct {
		name       string
		from, want mygo.Rectangle
	}{
		{"center", mygo.Rectangle{X: -1000, Y: 100, Width: 600, Height: 345}, mygo.Rectangle{X: -1170, Y: 100, Width: 940, Height: 680}},
		{"left edge", mygo.Rectangle{X: -1440, Y: 45, Width: 600, Height: 345}, mygo.Rectangle{X: -1440, Y: 45, Width: 940, Height: 680}},
		{"lower right", mygo.Rectangle{X: -600, Y: 525, Width: 600, Height: 345}, mygo.Rectangle{X: -940, Y: 198, Width: 940, Height: 680}},
	} {
		if got := fitBounds(tc.from, area, 940, 680); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
