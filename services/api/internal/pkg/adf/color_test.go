package adf

import "testing"

// The colors are those Atlassian's editors offer for text, highlights, cells
// and panels.
func TestNearestColor(t *testing.T) {
	for hex, want := range map[string]string{
		"#172b4d": "", "#FFFFFF": "", "#000": "", "": "", "red": "", "#zzzzzz": "",
		"#97a0af": "gray", "#f4f5f7": "gray",
		"#bf2600": "red", "#ff5630": "red", "#ffebe6": "red",
		"#ff991f": "orange", "#fedec8": "orange",
		"#ffc400": "yellow", "#fffae6": "yellow",
		"#36b37e": "green", "#e3fcef": "green", "#006644": "green",
		"#0747a6": "blue", "#4c9aff": "blue", "#deebff": "blue", "#00b8d9": "blue", "#e6fcff": "blue",
		"#6554c0": "purple", "#eae6ff": "purple",
		"#e774bb": "pink",
	} {
		if got := nearestColor(hex); got != want {
			t.Errorf("nearestColor(%q) = %q, want %q", hex, got, want)
		}
	}
}
