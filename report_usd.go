package main

import (
	"math"
	"strconv"
	"strings"
)

// formatUSD is the US-style dollar amount used by the image and the caption:
// "," thousands, "." decimals. >= $1000 whole dollars, $1–$999.99 two
// decimals, < $1 four significant digits. NaN, Inf and non-positive give "–".
// (The text fallback keeps formatPrice's Vietnamese separators.)
func formatUSD(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return "–"
	}
	whole := func(x float64) string { return "$" + commaGroup(strconv.FormatFloat(math.Round(x), 'f', 0, 64)) }
	switch {
	case v >= 1000:
		return whole(v)
	case v >= 1:
		if math.Round(v*100)/100 >= 1000 {
			return whole(v)
		}
		return "$" + strconv.FormatFloat(v, 'f', 2, 64)
	}
	prec := 3 - int(math.Floor(math.Log10(v)))
	s := strconv.FormatFloat(v, 'f', prec, 64)
	if f, _ := strconv.ParseFloat(s, 64); f >= 1 {
		return "$1.00"
	}
	return "$" + s
}

func commaGroup(digits string) string {
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}
