package enhancement

// ColorTransform is the colour part of a recipe as a function of one pixel, for
// callers that precompile it (the live preview). It is the same compiled
// pipeline Process uses, without the two position-dependent finishing steps:
// film grain and dither. Skin enhancement needs an analysed face and is not a
// per-pixel transform, so it is never part of it.
type ColorTransform struct{ p *pipeline }

// NewColorTransform compiles cfg. A configuration whose colour part changes
// nothing yields nil: the picture is to be left alone.
func NewColorTransform(cfg Config) (*ColorTransform, error) {
	cfg.Beauty = BeautyConfig{}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.IsIdentity() {
		return nil, nil
	}
	p, err := compile(cfg)
	if err != nil {
		return nil, err
	}
	return &ColorTransform{p: p}, nil
}

// RGB maps one sRGB-encoded pixel to graded values in 0..1.
func (t *ColorTransform) RGB(r, g, b uint8) (float64, float64, float64) {
	return t.p.grade(r, g, b)
}
