package adf

import "strconv"

// nearestColor maps a hex color to the closest of the colors the editor
// offers, which also adapt to dark mode. It returns "" for near-black and
// white, which are the default text and page colors, and for anything that is
// not a hex color.
func nearestColor(hex string) string {
	if len(hex) == 4 && hex[0] == '#' { // #rgb
		hex = string([]byte{'#', hex[1], hex[1], hex[2], hex[2], hex[3], hex[3]})
	}
	if len(hex) != 7 || hex[0] != '#' {
		return ""
	}
	rgb, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return ""
	}
	r, g, b := float64(rgb>>16)/255, float64(rgb>>8&0xff)/255, float64(rgb&0xff)/255

	high, low := max(r, g, b), min(r, g, b)
	light, chroma := (high+low)/2, high-low
	if light > 0.99 || light < 0.2 && chroma < 0.25 {
		return ""
	}
	if chroma < 0.06 || light < 0.9 && chroma < 0.16 {
		return "gray"
	}

	var hue float64
	switch high {
	case r:
		hue = 60 * (g - b) / chroma
	case g:
		hue = 60*(b-r)/chroma + 120
	default:
		hue = 60*(r-g)/chroma + 240
	}
	if hue < 0 {
		hue += 360
	}
	switch {
	case hue < 15 || hue >= 345:
		return "red"
	case hue < 40 && light < 0.35:
		return "brown"
	case hue < 40:
		return "orange"
	case hue < 70:
		return "yellow"
	case hue < 170:
		return "green"
	case hue < 245:
		return "blue"
	case hue < 300:
		return "purple"
	default:
		return "pink"
	}
}
