package domain

import "strings"

// code39 holds the bar pattern of each character: 1 is a bar, 0 a space, one
// module wide; two equal digits side by side make a wide element.
var code39 = map[rune]string{
	'0': "101001101101", '1': "110100101011", '2': "101100101011", '3': "110110010101", '4': "101001101011",
	'5': "110100110101", '6': "101100110101", '7': "101001011011", '8': "110100101101", '9': "101100101101",
	'A': "110101001011", 'B': "101101001011", 'C': "110110100101", 'D': "101011001011", 'E': "110101100101",
	'F': "101101100101", 'G': "101010011011", 'H': "110101001101", 'I': "101101001101", 'J': "101011001101",
	'K': "110101010011", 'L': "101101010011", 'M': "110110101001", 'N': "101011010011", 'O': "110101101001",
	'P': "101101101001", 'Q': "101010110011", 'R': "110101011001", 'S': "101101011001", 'T': "101011011001",
	'U': "110010101011", 'V': "100110101011", 'W': "110011010101", 'X': "100101101011", 'Y': "110010110101",
	'Z': "100110110101", '-': "100101011011", '.': "110010101101", '*': "100101101101",
}

// Bar is one black bar of a label, in modules.
type Bar struct{ X, W int }

// Barcode is a Code 39 symbol without check digit.
type Barcode struct {
	Bars  []Bar
	Width int // with a quiet zone of 10 modules on both sides
}

// Encode returns the symbol of a number, or an empty one when a character
// cannot be shown.
func Encode(text string) Barcode {
	var modules strings.Builder
	for _, r := range "*" + text + "*" {
		p, ok := code39[r]
		if !ok || r == '*' && modules.Len() > 0 && strings.Contains(text, "*") {
			return Barcode{}
		}
		modules.WriteString(p + "0")
	}
	const quiet = 10
	out := Barcode{Width: modules.Len() - 1 + 2*quiet}
	for i, r := range modules.String() {
		if r != '1' {
			continue
		}
		if n := len(out.Bars); n > 0 && out.Bars[n-1].X+out.Bars[n-1].W == i+quiet {
			out.Bars[n-1].W++
			continue
		}
		out.Bars = append(out.Bars, Bar{X: i + quiet, W: 1})
	}
	return out
}
