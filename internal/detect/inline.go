package detect

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"koto/internal/contract/proactive"
)

const maxInlineBytes = 120

var (
	reUnixTS   = regexp.MustCompile(`^\d{10}$|^\d{13}$`)
	reTimezone = regexp.MustCompile(`(?i)^(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\s+(UTC|GMT|PST|PDT|MST|MDT|CST|CDT|EST|EDT|CET|CEST|BST|IST|JST|KST|SGT|ICT|AEST|AEDT)$`)
	reUnit     = regexp.MustCompile(`(?i)^(-?\d+(?:\.\d+)?)\s*(°\s*[FC]|[FC]|km|mi|miles?|lb|lbs|kg|ft|feet|cm|in|inch(?:es)?|gal|l)$`)
	reHexColor = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	reISODate  = regexp.MustCompile(`^\d{4}-\d{1,2}-\d{1,2}$`)
	reMathChar = regexp.MustCompile(`^[0-9.\s+\-*/%^()]+$`)
)

var tzOffsets = map[string]int{
	"UTC":  0,
	"GMT":  0,
	"BST":  1 * 3600,
	"CET":  1 * 3600,
	"CEST": 2 * 3600,
	"IST":  5*3600 + 1800,
	"ICT":  7 * 3600,
	"SGT":  8 * 3600,
	"JST":  9 * 3600,
	"KST":  9 * 3600,
	"AEST": 10 * 3600,
	"AEDT": 11 * 3600,
	"PST":  -8 * 3600,
	"PDT":  -7 * 3600,
	"MST":  -7 * 3600,
	"MDT":  -6 * 3600,
	"CST":  -6 * 3600,
	"CDT":  -5 * 3600,
	"EST":  -5 * 3600,
	"EDT":  -4 * 3600,
}

func inlineSuggestions(text string) []proactive.Suggestion {
	if len(text) == 0 || len(text) > maxInlineBytes || strings.ContainsAny(text, "\r\n") {
		return nil
	}
	var out []proactive.Suggestion
	if s, ok := tryUnixTimestamp(text); ok {
		out = append(out, s)
	}
	if s, ok := tryTimezone(text); ok {
		out = append(out, s)
	}
	if s, ok := tryUnitConvert(text); ok {
		out = append(out, s)
	}
	if s, ok := tryHexColor(text); ok {
		out = append(out, s)
	}
	if s, ok := tryMathExpr(text); ok {
		out = append(out, s)
	}
	return out
}

func tryUnixTimestamp(text string) (proactive.Suggestion, bool) {
	if !reUnixTS.MatchString(text) {
		return proactive.Suggestion{}, false
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return proactive.Suggestion{}, false
	}
	var t time.Time
	unit := "seconds"
	switch len(text) {
	case 10:
		if n < 1000000000 || n > 4999999999 {
			return proactive.Suggestion{}, false
		}
		t = time.Unix(n, 0).In(time.Local)
	case 13:
		if n < 1000000000000 || n > 4999999999999 {
			return proactive.Suggestion{}, false
		}
		t = time.UnixMilli(n).In(time.Local)
		unit = "milliseconds"
	default:
		return proactive.Suggestion{}, false
	}
	full := t.Format("2006-01-02 15:04:05 MST")
	preview := t.Format("Jan 2, 2006 15:04")
	return proactive.Suggestion{
		ActionID:      "local-timestamp",
		Title:         full,
		Subtitle:      "Unix " + unit + " in local time · 0ms",
		Badge:         "Instant",
		InlinePreview: preview,
		Kind:          proactive.ActionLocal,
		Score:         96,
		RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
			return full, nil
		},
	}, true
}

func tryTimezone(text string) (proactive.Suggestion, bool) {
	m := reTimezone.FindStringSubmatch(text)
	if len(m) == 0 {
		return proactive.Suggestion{}, false
	}
	hour, err := strconv.Atoi(m[1])
	if err != nil {
		return proactive.Suggestion{}, false
	}
	minute := 0
	if m[2] != "" {
		minute, err = strconv.Atoi(m[2])
		if err != nil || minute < 0 || minute > 59 {
			return proactive.Suggestion{}, false
		}
	}
	ampm := strings.ToLower(m[3])
	if ampm != "" {
		if hour < 1 || hour > 12 {
			return proactive.Suggestion{}, false
		}
		if ampm == "am" && hour == 12 {
			hour = 0
		} else if ampm == "pm" && hour != 12 {
			hour += 12
		}
	} else if hour < 0 || hour > 23 {
		return proactive.Suggestion{}, false
	}
	tz := strings.ToUpper(m[4])
	offset, ok := tzOffsets[tz]
	if !ok {
		return proactive.Suggestion{}, false
	}
	loc := time.FixedZone(tz, offset)
	now := time.Now().In(loc)
	src := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, loc)
	dst := src.In(time.Local)
	res := dst.Format("15:04 MST")
	dayDiff := dst.YearDay() - src.YearDay()
	if dst.Year() > src.Year() {
		dayDiff = 1
	} else if dst.Year() < src.Year() {
		dayDiff = -1
	}
	if dayDiff > 0 {
		res += " (+1d)"
	} else if dayDiff < 0 {
		res += " (-1d)"
	}
	return proactive.Suggestion{
		ActionID:      "local-timezone",
		Title:         res,
		Subtitle:      fmt.Sprintf("%s → local time · 0ms", text),
		Badge:         "Instant",
		InlinePreview: res,
		Kind:          proactive.ActionLocal,
		Score:         94,
		RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
			return res, nil
		},
	}, true
}

func formatCleanNumber(v float64) string {
	if math.Abs(v) < 1e-12 {
		v = 0
	}
	rounded := math.Round(v*1e6) / 1e6
	s := strconv.FormatFloat(rounded, 'f', -1, 64)
	if s == "-0" {
		return "0"
	}
	return s
}

func tryUnitConvert(text string) (proactive.Suggestion, bool) {
	m := reUnit.FindStringSubmatch(text)
	if len(m) == 0 {
		return proactive.Suggestion{}, false
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return proactive.Suggestion{}, false
	}
	unit := strings.ToLower(strings.ReplaceAll(m[2], " ", ""))
	var outVal float64
	var outUnit string
	switch unit {
	case "°f", "f":
		// Avoid false positives on standalone hex-like or single-letter tokens when negative isn't present?
		// Still match "72 F" / "72°F" cleanly.
		outVal = (val - 32) * 5 / 9
		outUnit = "°C"
	case "°c", "c":
		outVal = val*9/5 + 32
		outUnit = "°F"
	case "km":
		outVal = val * 0.621371
		outUnit = "mi"
	case "mi", "mile", "miles":
		outVal = val * 1.60934
		outUnit = "km"
	case "lb", "lbs":
		outVal = val * 0.453592
		outUnit = "kg"
	case "kg":
		outVal = val * 2.20462
		outUnit = "lb"
	case "ft", "feet":
		outVal = val * 0.3048
		outUnit = "m"
	case "cm":
		outVal = val / 2.54
		outUnit = "in"
	case "in", "inch", "inches":
		outVal = val * 2.54
		outUnit = "cm"
	case "gal":
		outVal = val * 3.78541
		outUnit = "L"
	case "l":
		outVal = val / 3.78541
		outUnit = "gal"
	default:
		return proactive.Suggestion{}, false
	}
	// Round conversion to 2 decimals for tidy display.
	rounded := math.Round(outVal*100) / 100
	res := formatCleanNumber(rounded) + " " + outUnit
	return proactive.Suggestion{
		ActionID:      "local-unit",
		Title:         res,
		Subtitle:      text + " converted · 0ms",
		Badge:         "Instant",
		InlinePreview: res,
		Kind:          proactive.ActionLocal,
		Score:         94,
		RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
			return res, nil
		},
	}, true
}

func tryHexColor(text string) (proactive.Suggestion, bool) {
	m := reHexColor.FindStringSubmatch(text)
	if len(m) == 0 {
		return proactive.Suggestion{}, false
	}
	h := m[1]
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	r, err1 := strconv.ParseUint(h[0:2], 16, 8)
	g, err2 := strconv.ParseUint(h[2:4], 16, 8)
	b, err3 := strconv.ParseUint(h[4:6], 16, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return proactive.Suggestion{}, false
	}
	rgb := fmt.Sprintf("rgb(%d, %d, %d)", r, g, b)
	hsl := rgbToHSL(float64(r)/255, float64(g)/255, float64(b)/255)
	full := rgb + " · " + hsl
	return proactive.Suggestion{
		ActionID:      "local-color",
		Title:         rgb,
		Subtitle:      hsl + " · 0ms",
		Badge:         "Instant",
		InlinePreview: rgb,
		Kind:          proactive.ActionLocal,
		Score:         95,
		RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
			return full, nil
		},
	}, true
}

func rgbToHSL(r, g, b float64) string {
	maxC := max(r, max(g, b))
	minC := min(r, min(g, b))
	l := (maxC + minC) / 2
	var h, s float64
	if maxC != minC {
		d := maxC - minC
		if l > 0.5 {
			s = d / (2 - maxC - minC)
		} else {
			s = d / (maxC + minC)
		}
		switch maxC {
		case r:
			h = (g - b) / d
			if g < b {
				h += 6
			}
		case g:
			h = (b-r)/d + 2
		default:
			h = (r-g)/d + 4
		}
		h /= 6
	}
	return fmt.Sprintf("hsl(%d°, %d%%, %d%%)", int(math.Round(h*360)), int(math.Round(s*100)), int(math.Round(l*100)))
}

func tryMathExpr(text string) (proactive.Suggestion, bool) {
	if reISODate.MatchString(text) || !reMathChar.MatchString(text) {
		return proactive.Suggestion{}, false
	}
	if !strings.ContainsAny(text, "+-*/%^") {
		return proactive.Suggestion{}, false
	}
	// Reject standalone negative numbers (e.g. "-42") or hyphenated phone-like numbers when there is no other op.
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "-") && !strings.ContainsAny(trimmed[1:], "+-*/%^") {
		return proactive.Suggestion{}, false
	}
	p := mathParser{s: text}
	val, err := p.parseExpr()
	if err != nil {
		return proactive.Suggestion{}, false
	}
	p.skipWS()
	if p.pos != len(p.s) || math.IsNaN(val) || math.IsInf(val, 0) {
		return proactive.Suggestion{}, false
	}
	// Reject cases where the input contained no binary operator (e.g. "(-5)").
	if !p.sawBinary {
		return proactive.Suggestion{}, false
	}
	res := formatCleanNumber(val)
	preview := "= " + res
	return proactive.Suggestion{
		ActionID:      "local-math",
		Title:         preview,
		Subtitle:      trimmed + " = " + res + " · 0ms",
		Badge:         "Instant",
		InlinePreview: preview,
		Kind:          proactive.ActionLocal,
		Score:         96,
		RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
			return res, nil
		},
	}, true
}

type mathParser struct {
	s         string
	pos       int
	depth     int
	sawBinary bool
}

func (p *mathParser) skipWS() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
}

func (p *mathParser) parseExpr() (float64, error) {
	if p.depth > 32 {
		return 0, errMath
	}
	p.depth++
	defer func() { p.depth-- }()
	left, err := p.parseTerm()
	if err != nil {
		return 0, err
	}
	for {
		p.skipWS()
		if p.pos >= len(p.s) {
			break
		}
		op := p.s[p.pos]
		if op != '+' && op != '-' {
			break
		}
		p.pos++
		right, err := p.parseTerm()
		if err != nil {
			return 0, err
		}
		p.sawBinary = true
		if op == '+' {
			left += right
		} else {
			left -= right
		}
	}
	return left, nil
}

func (p *mathParser) parseTerm() (float64, error) {
	left, err := p.parsePower()
	if err != nil {
		return 0, err
	}
	for {
		p.skipWS()
		if p.pos >= len(p.s) {
			break
		}
		op := p.s[p.pos]
		if op != '*' && op != '/' && op != '%' {
			break
		}
		p.pos++
		right, err := p.parsePower()
		if err != nil {
			return 0, err
		}
		p.sawBinary = true
		switch op {
		case '*':
			left *= right
		case '/':
			if right == 0 {
				return 0, errMath
			}
			left /= right
		case '%':
			if right == 0 {
				return 0, errMath
			}
			left = math.Mod(left, right)
		}
	}
	return left, nil
}

func (p *mathParser) parsePower() (float64, error) {
	base, err := p.parseUnary()
	if err != nil {
		return 0, err
	}
	p.skipWS()
	if p.pos < len(p.s) && p.s[p.pos] == '^' {
		p.pos++
		exp, err := p.parsePower()
		if err != nil {
			return 0, err
		}
		p.sawBinary = true
		return math.Pow(base, exp), nil
	}
	return base, nil
}

func (p *mathParser) parseUnary() (float64, error) {
	p.skipWS()
	if p.pos < len(p.s) {
		switch p.s[p.pos] {
		case '-':
			p.pos++
			v, err := p.parseUnary()
			return -v, err
		case '+':
			p.pos++
			return p.parseUnary()
		}
	}
	return p.parsePrimary()
}

func (p *mathParser) parsePrimary() (float64, error) {
	p.skipWS()
	if p.pos >= len(p.s) {
		return 0, errMath
	}
	if p.s[p.pos] == '(' {
		p.pos++
		v, err := p.parseExpr()
		if err != nil {
			return 0, err
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ')' {
			return 0, errMath
		}
		p.pos++
		return v, nil
	}
	start := p.pos
	dots := 0
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		if c >= '0' && c <= '9' {
			p.pos++
		} else if c == '.' {
			dots++
			if dots > 1 {
				return 0, errMath
			}
			p.pos++
		} else {
			break
		}
	}
	if p.pos == start || p.s[start:p.pos] == "." {
		return 0, errMath
	}
	v, err := strconv.ParseFloat(p.s[start:p.pos], 64)
	if err != nil {
		return 0, errMath
	}
	return v, nil
}

var errMath = fmt.Errorf("invalid expression")
