package trace

import (
	"bytes"
	"image"
	"image/png"

	"github.com/muthuishere/ctx-optimize/internal/e2e/proxy"
	"github.com/muthuishere/ctx-optimize/internal/e2e/wire"
)

var proxyUsage = proxy.Usage{In: 3, Out: 1}

type wireImage = wire.Image

func tinyPNG() []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	return buf.Bytes()
}
