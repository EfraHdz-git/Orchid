// Package qrcode renders QR codes for walk-up approvals: rows of modules
// for the local UI (drawn as SVG in the browser) and half-block text for
// terminals.
package qrcode

import (
	"strings"

	"rsc.io/qr"
)

const quiet = 2 // quiet zone in modules (4 is the spec; 2 scans fine on screens)

// Rows returns the code as strings of '1' (dark) and '0', with a quiet zone.
func Rows(text string) ([]string, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	n := c.Size + 2*quiet
	rows := make([]string, n)
	for y := range n {
		var b strings.Builder
		for x := range n {
			if c.Black(x-quiet, y-quiet) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		rows[y] = b.String()
	}
	return rows, nil
}

// Terminal renders the code with half blocks, two module rows per line,
// light on dark terminals and dark on light ones alike (inverted modules).
func Terminal(text string) (string, error) {
	rows, err := Rows(text)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for y := 0; y < len(rows); y += 2 {
		for x := range len(rows[y]) {
			top := rows[y][x] == '1'
			bottom := y+1 < len(rows) && rows[y+1][x] == '1'
			// Dark modules print as spaces, light ones as blocks, so the code
			// reads correctly on the dark background most terminals use.
			switch {
			case top && bottom:
				b.WriteString(" ")
			case top:
				b.WriteString("▄")
			case bottom:
				b.WriteString("▀")
			default:
				b.WriteString("█")
			}
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}
