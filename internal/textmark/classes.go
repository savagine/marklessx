package textmark

import "unicode"

type class uint8

const (
	visible   class = iota
	zeroWidth       // joiners, zero-width spaces, fillers, soft hyphen
	variation       // variation selectors
	tagChar         // U+E0000 block
	bidi            // directional controls
	control         // C0/C1 controls and non-characters
	space           // non-ASCII spaces
	private         // private-use areas
)

func classify(r rune) class {
	switch {
	case r < 0x80:
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r' && r != '\f') || r == 0x7F {
			return control
		}
		return visible
	case r < 0xA0:
		return control
	case r == 0xAD, r == 0x34F, r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5, r == 0x3164, r == 0xFFA0, r == 0xFEFF:
		return zeroWidth
	case r == 0xA0, r == 0x1680, r >= 0x2000 && r <= 0x200A, r == 0x202F, r == 0x205F, r == 0x3000:
		return space
	case r < 0x600:
		return visible
	case r == 0x61C, r == 0x200E, r == 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return bidi
	case r >= 0x180B && r <= 0x180F:
		return variation
	case r >= 0x200B && r <= 0x200D, r >= 0x2060 && r <= 0x2065, r >= 0x206A && r <= 0x206F:
		return zeroWidth
	case r == 0x2028, r == 0x2029, r >= 0xFFF9 && r <= 0xFFFB, r >= 0xFDD0 && r <= 0xFDEF, r&0xFFFE == 0xFFFE:
		return control
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF:
		return variation
	case r >= 0xE0000 && r <= 0xE0FFF:
		return tagChar
	case r >= 0x1D173 && r <= 0x1D17A, r >= 0x1BCA0 && r <= 0x1BCA3, r >= 0xFFF0 && r <= 0xFFF8:
		return zeroWidth
	case r >= 0xE000 && r <= 0xF8FF, r >= 0xF0000:
		return private
	}
	return visible
}

func in(r, lo, hi rune) bool { return r >= lo && r <= hi }

// complexScript covers scripts where joiners change how letters are shaped.
func complexScript(r rune) bool {
	return in(r, 0x600, 0x109F) || in(r, 0x1780, 0x18AF) || in(r, 0x1900, 0x1CFF) || in(r, 0xA800, 0xABFF) ||
		in(r, 0xFB50, 0xFDCF) || in(r, 0xFE70, 0xFEFC) || in(r, 0x10A00, 0x11FFF) || in(r, 0x1E900, 0x1E95F)
}

// unspacedScript covers scripts that use U+200B to mark line breaks.
func unspacedScript(r rune) bool {
	return in(r, 0xE00, 0xFFF) || in(r, 0x1000, 0x109F) || in(r, 0x1780, 0x17FF) || in(r, 0x1950, 0x19DF) || in(r, 0x1A20, 0x1AAF)
}

func rtl(r rune) bool {
	return in(r, 0x590, 0x8FF) || in(r, 0xFB1D, 0xFDFF) || in(r, 0xFE70, 0xFEFC) || in(r, 0x10800, 0x10FFF) || in(r, 0x1E800, 0x1EFFF)
}

func cjk(r rune) bool {
	return in(r, 0x2E80, 0x9FFF) || in(r, 0xF900, 0xFAFF) || in(r, 0xFF00, 0xFFEF) || in(r, 0x20000, 0x3FFFF) || in(r, 0xAC00, 0xD7AF)
}

func emoji(r rune) bool {
	return in(r, 0x1F000, 0x1FAFF) || in(r, 0x2190, 0x2BFF) || in(r, 0x20E3, 0x20E3)
}

// emojiBase lists what U+FE0E/U+FE0F may follow.
func emojiBase(r rune) bool {
	switch r {
	case '#', '*', 0xA9, 0xAE, 0x203C, 0x2049, 0x2122, 0x2139, 0x3030, 0x303D, 0x3297, 0x3299:
		return true
	}
	return in(r, '0', '9') || emoji(r)
}

func selectorFits(prev, vs rune) bool {
	switch {
	case in(vs, 0x180B, 0x180F):
		return in(prev, 0x1800, 0x18AF)
	case in(vs, 0xE0100, 0xE01EF):
		return in(prev, 0x3400, 0x9FFF) || in(prev, 0xF900, 0xFAFF) || in(prev, 0x20000, 0x3FFFF)
	case vs >= 0xFE0E:
		return emojiBase(prev) || in(prev, 0x13000, 0x143FF)
	}
	return prev == '0' || in(prev, 0x2200, 0x2AFF) || in(prev, 0x1000, 0x109F) || in(prev, 0xA840, 0xA877) ||
		in(prev, 0x13000, 0x143FF) || cjk(prev)
}

// lookalikes maps Cyrillic, Greek and other letters to the Latin letter they
// imitate. Letters with a common technical use of their own (alpha, mu, nu,
// rho...) are left out on purpose.
var lookalikes = map[rune]rune{
	'А': 'A', 'В': 'B', 'С': 'C', 'Е': 'E', 'Н': 'H', 'І': 'I', 'Ј': 'J', 'К': 'K', 'М': 'M', 'О': 'O', 'Р': 'P',
	'Ѕ': 'S', 'Т': 'T', 'Х': 'X', 'У': 'Y', 'Ү': 'Y', 'Ԛ': 'Q', 'Ԝ': 'W', 'Ԍ': 'G',
	'а': 'a', 'с': 'c', 'ԁ': 'd', 'е': 'e', 'һ': 'h', 'і': 'i', 'ј': 'j', 'ӏ': 'l', 'о': 'o', 'р': 'p', 'ԛ': 'q',
	'ѕ': 's', 'у': 'y', 'ѵ': 'v', 'ԝ': 'w', 'х': 'x', 'ү': 'y',
	'Α': 'A', 'Β': 'B', 'Ε': 'E', 'Ζ': 'Z', 'Η': 'H', 'Ι': 'I', 'Κ': 'K', 'Μ': 'M', 'Ν': 'N', 'Ο': 'O', 'Ρ': 'P',
	'Τ': 'T', 'Υ': 'Y', 'Χ': 'X', 'ο': 'o',
	'ɡ': 'g', 'ⅼ': 'l', 'ⅰ': 'i', 'օ': 'o', 'ս': 'u', 'ո': 'n', 'հ': 'h',
}

func latin(r rune) bool {
	return in(r, 'a', 'z') || in(r, 'A', 'Z') || (r >= 0xC0 && r < 0x250 && unicode.IsLetter(r))
}
