package app

import (
	"fmt"
	"io"
	"strings"

	"github.com/muthuishere/ctx-optimize/internal/imgcard"
	"github.com/muthuishere/ctx-optimize/internal/imgocr"
	"github.com/muthuishere/ctx-optimize/internal/store"
)

// The ADR 56 image settings are strings and ints under compress.*. The ints
// (image_ocr_timeout_ms, image_small_floor) ride the shared int table; the
// strings live here with their own validation.

var imageStringKeys = []string{"compress.image_mode", "compress.image_ocr_engine", "compress.image_ocr_command",
	"compress.image_ocr_format", "compress.image_variants", "compress.image_gray", "compress.agy_image"}

func imageKeyNames() []string {
	return append(append([]string{}, imageStringKeys...), "compress.image_ocr_timeout_ms", "compress.image_small_floor")
}

func imageStringField(c *store.CompressConfig, key string) *string {
	switch key {
	case "compress.image_mode":
		return &c.ImageMode
	case "compress.image_ocr_engine":
		return &c.ImageOCREngine
	case "compress.image_ocr_command":
		return &c.ImageOCRCommand
	case "compress.image_ocr_format":
		return &c.ImageOCRFormat
	case "compress.image_variants":
		return &c.ImageVariants
	case "compress.image_gray":
		return &c.ImageGray
	case "compress.agy_image":
		return &c.AgyImage
	}
	return nil
}

func oneOf(key, v string, ok ...string) error {
	for _, o := range ok {
		if v == o {
			return nil
		}
	}
	return fmt.Errorf("%s must be one of: %s", key, strings.Join(ok, ", "))
}

// validateImageValue checks one string setting; "" restores the default.
func validateImageValue(key, v string) error {
	if v == "" {
		return nil
	}
	switch key {
	case "compress.agy_image":
		return oneOf(key, v, "on", "off")
	case "compress.image_mode":
		return oneOf(key, v, "off", "shrink", "ocr")
	case "compress.shunt_mode":
		return oneOf(key, v, "off", "route")
	case "compress.image_ocr_engine":
		return oneOf(key, v, "auto", "os", "command")
	case "compress.image_ocr_format":
		return oneOf(key, v, imgocr.Formats...)
	case "compress.image_ocr_command":
		return imgocr.ValidateCommand(v)
	case "compress.image_variants", "compress.image_gray":
		if _, err := imgcard.ParsePercents(v); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

// configImageString reads or sets one string setting. "0", "default" or an
// empty value restores the default.
func configImageString(args []string, c *store.CompressConfig, p *string, save func() error, label func(string) string, stdout io.Writer) error {
	if len(args) == 1 {
		fmt.Fprintln(stdout, *p)
		return nil
	}
	v := strings.Join(args[1:], " ")
	if v == "0" || v == "default" {
		v = ""
	}
	if err := validateImageValue(args[0], v); err != nil {
		return err
	}
	*p = v
	if save != nil {
		if err := save(); err != nil {
			return err
		}
	}
	if v == "" {
		fmt.Fprintf(stdout, "%s = (default)\n", label(args[0]))
	} else {
		fmt.Fprintf(stdout, "%s = %s\n", label(args[0]), v)
	}
	return nil
}
