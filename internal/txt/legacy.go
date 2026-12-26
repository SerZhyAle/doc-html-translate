package txt

import (
	"strings"
	"unicode"

	"golang.org/x/text/encoding/charmap"

	"doc-html-translate/internal/textutil"
)

// legacyCandidates are the pre-Unicode code pages this app's audience actually produces:
// Russian/Ukrainian DOS and early-web text, as WHATWG labels so they resolve to the same tables
// as the extension's TextDecoder. Ordered most-likely-first so an exact score tie resolves to
// the common case; in practice the frequency score below separates them.
var legacyCandidates = []string{"windows-1251", "koi8-r", "ibm866", "iso-8859-5"}

// westernLabel is the last rung of the decode ladder: bytes that are neither UTF-8 nor
// confidently Cyrillic are read as the Western default code page.
const westernLabel = "windows-1252"

// ruLetterFreq is the relative frequency (percent) of each lowercase Russian letter in
// ordinary text. It is what lets the detector tell the *right* code page from a wrong one
// that also yields Cyrillic: decoding cp1251 bytes as KOI8-R still produces Russian letters
// (the two swap the same byte range), but the *wrong* letters - common ones land on rare
// ones - so scoring each decoding by how natural its letter mix is picks the real encoding.
// Counting Cyrillic letters alone cannot: three of the four candidates score alike.
var ruLetterFreq = map[rune]float64{
	'о': 10.98, 'е': 8.45, 'а': 8.01, 'и': 7.35, 'н': 6.70, 'т': 6.26,
	'с': 5.47, 'р': 4.73, 'в': 4.54, 'л': 4.40, 'к': 3.49, 'м': 3.21,
	'д': 2.98, 'п': 2.81, 'у': 2.62, 'я': 2.01, 'ы': 1.90, 'ь': 1.74,
	'г': 1.70, 'з': 1.65, 'б': 1.59, 'ч': 1.44, 'й': 1.21, 'х': 0.97,
	'ж': 0.94, 'ш': 0.73, 'ю': 0.64, 'ц': 0.48, 'щ': 0.36, 'э': 0.32,
	'ф': 0.26, 'ъ': 0.04, 'ё': 0.04,
}

// cyrillicFit scores a decoded string two ways, because choosing the encoding and trusting
// the choice are different questions:
//   - freqWeight: the summed expected frequency of the Russian letters present. This picks
//     the best candidate. Decoding cp1251 Russian as KOI8-R yields about as *many* Cyrillic
//     letters (the two swap the same byte range), but the *wrong* ones - common letters land
//     on rare ones - so the natural decoding scores highest. Counting letters alone cannot
//     separate them; weighting by frequency does.
//   - fraction: Russian letters as a share of all runes. This is the confidence signal.
//     Real Russian is mostly Russian letters; a non-Russian legacy file (French Latin-1, a
//     stray binary) decodes to mostly ASCII and punctuation with only a few bytes landing on
//     Cyrillic, so its fraction stays low even when its freqWeight happens to top the others.
func cyrillicFit(s string) (freqWeight, fraction float64, letters, runes int) {
	for _, r := range s {
		runes++
		if f, ok := ruLetterFreq[unicode.ToLower(r)]; ok {
			freqWeight += f
			letters++
		}
	}
	if runes > 0 {
		fraction = float64(letters) / float64(runes)
	}
	return freqWeight, fraction, letters, runes
}

// minCyrillicFraction is the confidence floor. Measured: the real cp1251 corpus fixture is
// 0.76 Russian letters by rune, while French Latin-1 mis-read as KOI8-R (which otherwise wins
// on freqWeight) is 0.17 - only its handful of accented bytes land on Cyrillic. 0.30 sits well
// clear of both, so genuine Cyrillic legacy text is decoded and everything else falls through to
// the Western code page rather than being forced into a wrong alphabet.
const minCyrillicFraction = 0.30

// DOS box-drawing and block-character detection thresholds. Mirrors extension/src/txt.js
// (docs/PARITY.md):
//   - dosBoxMinRun: identical-byte run length in 0xB0..0xDF (3 rejects common 2-letter Russian
//     doubles in KOI8-R/CP1251 while matching horizontal borders and block banners).
//   - dosBoxMinRunBytes: minimum total bytes in qualifying runs.
//   - dosBoxMinRunPercent: qualifying run bytes as a percentage of all high bytes (>= 0x80).
//   - dosCyrMinLetters / dosCyrMinRun / dosCyrMinDistinct / dosCyrMinAvgFreq: when DOS
//     box-drawing is detected, choose ibm866 over cp437 only when the non-box high bytes form
//     real Russian text (at least one run of >= 3 Cyrillic letters with >= 2 distinct letters,
//     rejecting repeated CP437 symbols such as "»»»", "«««", or "≡≡≡").
const (
	dosBoxMinRun        = 3
	dosBoxMinRunBytes   = 6
	dosBoxMinRunPercent = 10
	dosCyrMinLetters    = 3
	dosCyrMinRun        = 3
	dosCyrMinDistinct   = 2
	dosCyrMinAvgFreq    = 1.5
)

func isDOSBoxByte(b byte) bool {
	return b >= 0xB0 && b <= 0xDF
}

// decodeCP437 decodes DOS CP437 bytes using x/text/encoding/charmap.CodePage437 (ASCII 0x00..0x7F
// unchanged, 0x80..0xFF mapped to their Unicode code points). WHATWG Encoding Standard has no
// ibm437 label; extension/src/txt.js carries the identical 0x80..0xFF table (CP437_HIGH), pinned
// byte-for-byte by TestParityLegacyTextTables.
func decodeCP437(raw []byte) string {
	var sb strings.Builder
	sb.Grow(len(raw) * 2)
	for _, b := range raw {
		if b < 0x80 {
			sb.WriteByte(b)
		} else {
			sb.WriteRune(charmap.CodePage437.DecodeByte(b))
		}
	}
	return sb.String()
}

// looksDOSBoxDrawing reports whether non-UTF-8 bytes carry DOS box-drawing or block-element runs
// (0xB0..0xDF), separating CP437/CP866 art and framed tables from Cyrillic/Western prose.
// Mirrors looksDosBoxDrawing in extension/src/txt.js.
func looksDOSBoxDrawing(raw []byte) bool {
	highBytes := 0
	runBytes := 0
	for i := 0; i < len(raw); {
		b := raw[i]
		if b < 0x80 {
			i++
			continue
		}
		if !isDOSBoxByte(b) {
			highBytes++
			i++
			continue
		}
		j := i + 1
		for j < len(raw) && raw[j] == b {
			j++
		}
		runLen := j - i
		highBytes += runLen
		if runLen >= dosBoxMinRun {
			runBytes += runLen
		}
		i = j
	}
	return runBytes >= dosBoxMinRunBytes && runBytes*100 >= highBytes*dosBoxMinRunPercent
}

// hasCyrillicWordRun reports whether s contains at least one contiguous run of Russian letters
// with length >= dosCyrMinRun and at least dosCyrMinDistinct distinct lowercase letters.
// Mirrors hasCyrillicWordRun in extension/src/txt.js.
func hasCyrillicWordRun(s string) bool {
	runLen := 0
	seen := make(map[rune]struct{}, dosCyrMinDistinct)
	for _, r := range s {
		low := unicode.ToLower(r)
		if _, ok := ruLetterFreq[low]; ok {
			runLen++
			seen[low] = struct{}{}
			if runLen >= dosCyrMinRun && len(seen) >= dosCyrMinDistinct {
				return true
			}
		} else if runLen > 0 {
			runLen = 0
			clear(seen)
		}
	}
	return false
}

// detectDOSBoxDrawing chooses ibm866 or cp437 for bytes that carry DOS box-drawing runs.
// Mirrors detectDosBoxDrawing in extension/src/txt.js.
func detectDOSBoxDrawing(raw []byte) (text, encName string, ok bool) {
	if !looksDOSBoxDrawing(raw) {
		return "", "", false
	}
	nonBoxHighBytes := 0
	for _, b := range raw {
		if b >= 0x80 && !isDOSBoxByte(b) {
			nonBoxHighBytes++
		}
	}
	if nonBoxHighBytes >= dosCyrMinLetters {
		if codec, found := textutil.LookupCodec("ibm866"); found {
			decoded := codec.Decode(raw)
			weight, _, letters, _ := cyrillicFit(decoded)
			if letters >= dosCyrMinLetters &&
				letters*2 >= nonBoxHighBytes &&
				weight >= float64(letters)*dosCyrMinAvgFreq &&
				hasCyrillicWordRun(decoded) {
				return decoded, codec.Name(), true
			}
		}
	}
	return decodeCP437(raw), "cp437", true
}

// detectLegacy decodes bytes that carry no BOM and are not valid UTF-8 - a DOS box-drawing file
// (CP866 or CP437) or a text file in a pre-Unicode Cyrillic code page. DOS box-drawing runs are
// checked first because 0xB0..0xDF overlap Cyrillic letter ranges in ISO-8859-5, KOI8-R, and
// Windows-1251; otherwise it tries each Cyrillic candidate, keeps the most Russian-looking result
// by freqWeight, and commits only when that result is confidently Cyrillic by fraction. Returns
// ok=false so the caller falls back to the Western code page.
func detectLegacy(raw []byte) (text, encName string, ok bool) {
	if text, encName, ok := detectDOSBoxDrawing(raw); ok {
		return text, encName, true
	}
	bestWeight := -1.0
	var bestText, bestName string
	var bestFraction float64
	for _, label := range legacyCandidates {
		codec, found := textutil.LookupCodec(label)
		if !found {
			continue
		}
		decoded := codec.Decode(raw)
		weight, fraction, _, _ := cyrillicFit(decoded)
		if weight > bestWeight {
			bestWeight, bestText, bestName, bestFraction = weight, decoded, codec.Name(), fraction
		}
	}
	if bestWeight < 0 || bestFraction < minCyrillicFraction {
		return "", "", false
	}
	return bestText, bestName, true
}
