package imgrender

import (
	"bytes"
	"image"
	"regexp"
	"strings"
	"testing"
)

func TestInlineScreenRefreshClearsAllCellsBeforePaintingAnyImage(t *testing.T) {
	var out bytes.Buffer
	d := testDisplay(&out, GraphicsITerm)
	var frames []Frame
	for i := 0; i < 3; i++ {
		data := testPNG(t, 20+i, 30)
		frames = append(frames, Frame{Active: true, PNG: data, Hash: FrameHash(data), Layout: NewViewport().LayoutIn(image.Pt(20+i, 30), d.geometry, image.Rect(i*30, 2, (i+1)*30, 30))})
	}
	d.SetFrames(frames)
	d.Write([]byte(d.FrameMarker() + "initial sizes"))
	out.Reset()
	d.Write([]byte(d.FrameMarker() + "updated status"))
	output := out.String()
	firstImage := strings.Index(output, "\x1b]1337;File=")
	if firstImage < 0 || strings.Count(output, "\x1b]1337;File=") != 3 {
		t.Fatal("refresh did not repaint all sizes")
	}
	for _, erase := range regexp.MustCompile(`\x1b\[[0-9]+X`).FindAllStringIndex(output, -1) {
		if erase[0] > firstImage {
			t.Fatal("later column erased cells after another image was already repainted")
		}
		if erase[0] >= strings.Index(output, "updated status") {
			t.Fatal("cleanup could erase updated labels")
		}
	}
	out.Reset()
	d.slots[1].dirty = true // only one cell needs a refresh; its neighbors must survive
	d.Present()
	output = out.String()
	firstImage = strings.Index(output, "\x1b]1337;File=")
	if firstImage < 0 || strings.Count(output, "\x1b]1337;File=") != 3 {
		t.Fatal("partial refresh did not restore the whole batch")
	}
	for _, erase := range regexp.MustCompile(`\x1b\[[0-9]+X`).FindAllStringIndex(output, -1) {
		if erase[0] > firstImage {
			t.Fatal("Present erased a previously repainted image")
		}
	}
	out.Reset()
	d.Present()
	if out.Len() != 0 {
		t.Fatal("idle presenter kept erasing/repainting all images")
	}
}

func TestMultiFramePresenterWaitsForOneLayoutAndCleansEverySlot(t *testing.T) {
	for _, backend := range []GraphicsMode{GraphicsKitty, GraphicsITerm} {
		t.Run(backend.String(), func(t *testing.T) {
			var out bytes.Buffer
			d := testDisplay(&out, backend)
			var frames []Frame
			for i := 0; i < 3; i++ {
				data := testPNG(t, 20+i, 30)
				frames = append(frames, Frame{Active: true, PNG: data, Hash: FrameHash(data), Layout: NewViewport().LayoutIn(image.Pt(20+i, 30), d.geometry, image.Rect(i*30, 2, (i+1)*30, 30))})
			}
			d.SetFrames(frames)
			d.Present()
			if out.Len() != 0 {
				t.Fatal("painted before text layout")
			}
			d.Write([]byte(d.FrameMarker() + "three sizes"))
			needle := "a=t,f=100"
			if backend == GraphicsITerm {
				needle = "File=inline=1"
			}
			if strings.Count(out.String(), needle) != 3 {
				t.Fatal("did not draw all three images")
			}
			out.Reset()
			old := d.FrameMarker()
			frames[2].Layout.Column++
			d.SetFrames(frames)
			d.Present()
			d.Write([]byte(old + "obsolete text"))
			if strings.Contains(out.String(), "a=p") || strings.Contains(out.String(), "File=inline=1") {
				t.Fatal("child painted before matching resized text")
			}
			d.Write([]byte(d.FrameMarker() + "resized text"))
			out.Reset()
			d.SetFrame(Frame{})
			d.Write([]byte(d.FrameMarker() + "main TUI"))
			d.Close()
			if backend == GraphicsKitty && strings.Count(out.String(), "a=d,d=I") != 3 {
				t.Fatal("did not remove exactly the three owned images")
			}
			if strings.Contains(out.String(), "d=A") {
				t.Fatal("deleted another client's images")
			}
		})
	}
}
