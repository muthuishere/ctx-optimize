package imgocr

import _ "embed"

// sample is a 640x200 PNG reading "IMG-4242" in black on white: what
// ocr-check runs the configured engine on.
//
//go:embed sample.png
var sample []byte

// SampleText is the text SamplePNG should read as.
const SampleText = "IMG-4242"

// SamplePNG returns the embedded test image.
func SamplePNG() []byte { return append([]byte(nil), sample...) }
