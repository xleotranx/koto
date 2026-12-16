package proactive

import (
	"image/png"
	"os"
	"testing"

	"koto/internal/platform"

	"github.com/egoist/mygo/ui"
)

func TestTriggerFitsItsLabels(t *testing.T) {
	inst := newRig(t)
	for _, name := range []string{"Fix", "Interactive Checklist", "Rewrite this in the calm voice of a patient editor"} {
		id := inst.setQuickAct.Get()
		for i := range inst.actions {
			if inst.actions[i].ID == id {
				inst.actions[i].Name = name
			}
		}
		ui.NewTester(inst.triggerView, 160, triggerHeight).Frame() // measures
		tt := ui.NewTester(inst.triggerView, inst.trigWidth, triggerHeight)
		tt.Frame()
		ask, ok := tt.Find("Ask")
		if !ok || ask.X+ask.W > float32(inst.trigWidth)-4 {
			t.Errorf("%q: Ask at %+v does not fit in %d", name, ask, inst.trigWidth)
		}
		if inst.trigWidth > 280 {
			t.Errorf("%q: pill is %d wide", name, inst.trigWidth)
		}
		if dir := os.Getenv("KOTO_TRIGGER_SHOTS"); dir != "" {
			tt.SetScale(3)
			tt.Frame()
			f, _ := os.Create(dir + "/" + name + ".png")
			_ = png.Encode(f, tt.Image())
			f.Close()
		}
	}
}

func TestTriggerStaysOffTheSelection(t *testing.T) {
	pt := platform.Point{X: 300, Y: 400}
	if _, y := triggerOrigin(pt, true); y+triggerHeight >= pt.Y {
		t.Errorf("upward drag: pill reaches %d, over the selection below %d", y+triggerHeight, pt.Y)
	}
	if _, y := triggerOrigin(pt, false); y <= pt.Y {
		t.Errorf("downward drag: pill starts at %d, over the selection above %d", y, pt.Y)
	}
}
