package ui

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestImagePreviewSwitchesBetweenFitAndActual(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	source := &core.ImageSource{Data: data.Bytes()}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return imagePreviewWindowBody(cx, source, "http://zentao.example/biz/file-read-1.png")
	}, workbenchTestOptions(nsgotest.Size(900, 700))...)

	app.Find("id:image-preview-window")
	app.Find("id:image-preview-fit")
	app.Find("text:http://zentao.example/biz/file-read-1.png")
	app.Press("id:image-view-actual")
	app.Settle()
	app.Find("id:image-preview-actual")
	app.Press("id:image-view-fit")
	app.Settle()
	app.Find("id:image-preview-fit")
}
