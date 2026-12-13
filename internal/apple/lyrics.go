package apple

import (
	"encoding/xml"
	"io"
	"math"
	"net/url"
	"strconv"
	"strings"

	"bitchord/internal/music"
)

// Lyrics fetches word-synced (syllable-lyrics) or line-synced TTML lyrics
// and songwriter credits for a track.
func (s *Source) Lyrics(id string) (*music.Lyrics, error) {
	if !s.c.signedIn() {
		return nil, music.ErrSignIn
	}
	if isMine(id) {
		catID, err := s.c.catalogCopy("songs", id)
		if err != nil {
			return nil, err
		}
		if catID == "" {
			return nil, music.ErrUnavailable
		}
		id = catID
	}

	var ttml string
	for _, suffix := range []string{"/syllable-lyrics", "/lyrics"} {
		var ans wireAnswer
		err := s.c.get(s.c.catalogPath("/songs/"+url.PathEscape(id)+suffix), nil, &ans)
		if err != nil {
			if isNotFound(err) {
				continue
			}
			// Try fallback endpoint on first attempt before returning error.
			if suffix == "/syllable-lyrics" {
				continue
			}
			return nil, err
		}
		if len(ans.Data) > 0 && strings.TrimSpace(ans.Data[0].Attributes.TTML) != "" {
			ttml = ans.Data[0].Attributes.TTML
			break
		}
	}
	if ttml == "" {
		return nil, music.ErrUnavailable
	}
	return parseTTML(ttml)
}

// parseTTML parses Apple Music TTML XML into timed music.Lyrics with
// word-level LyricWord timings, translations, and songwriter credits.
func parseTTML(src string) (*music.Lyrics, error) {
	dec := xml.NewDecoder(strings.NewReader(src))
	var out music.Lyrics
	seenWriter := map[string]bool{}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "songwriter":
			var name string
			if err := dec.DecodeElement(&name, &start); err == nil {
				name = strings.TrimSpace(name)
				if name != "" && !seenWriter[name] {
					seenWriter[name] = true
					out.Writers = append(out.Writers, name)
				}
			}
		case "p":
			line, ok, err := parseTTMLParagraph(dec, start)
			if err != nil {
				return nil, err
			}
			if ok {
				out.Lines = append(out.Lines, line)
			}
		}
	}

	if len(out.Lines) == 0 {
		return nil, music.ErrUnavailable
	}
	return &out, nil
}

func parseTTMLParagraph(dec *xml.Decoder, pStart xml.StartElement) (music.LyricLine, bool, error) {
	lineStart, _ := parseTTMLTime(xmlAttr(pStart.Attr, "begin"))
	lineEnd, _ := parseTTMLTime(xmlAttr(pStart.Attr, "end"))

	var words []music.LyricWord
	var plainText strings.Builder
	var translation strings.Builder

	for {
		tok, err := dec.Token()
		if err != nil {
			return music.LyricLine{}, false, err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			if t.Name.Local == "p" {
				text := strings.TrimSpace(plainText.String())
				if len(words) > 0 {
					// Trim trailing whitespace on the last word while preserving inter-word spaces.
					words[len(words)-1].Text = strings.TrimRight(words[len(words)-1].Text, " \t\n\r")
					if text == "" {
						var joined strings.Builder
						for _, w := range words {
							joined.WriteString(w.Text)
						}
						text = strings.TrimSpace(joined.String())
					}
				}
				if text == "" {
					return music.LyricLine{}, false, nil
				}
				return music.LyricLine{
					Start:       lineStart,
					End:         lineEnd,
					Text:        text,
					Translation: strings.TrimSpace(translation.String()),
					Words:       words,
				}, true, nil
			}
		case xml.CharData:
			s := normalizeSpaces(string(t))
			if s == "" {
				continue
			}
			plainText.WriteString(s)
			// Attach inter-word whitespace to the previous timed word so joined words match line text.
			if len(words) > 0 && strings.TrimSpace(s) == "" && !strings.HasSuffix(words[len(words)-1].Text, " ") {
				words[len(words)-1].Text += " "
			}
		case xml.StartElement:
			if t.Name.Local != "span" {
				if err := dec.Skip(); err != nil {
					return music.LyricLine{}, false, err
				}
				continue
			}
			role := xmlAttr(t.Attr, "role")
			beginAttr := xmlAttr(t.Attr, "begin")
			endAttr := xmlAttr(t.Attr, "end")

			switch role {
			case "x-translation":
				txt, err := readInnerText(dec, "span")
				if err != nil {
					return music.LyricLine{}, false, err
				}
				if txt != "" {
					if translation.Len() > 0 {
						translation.WriteByte(' ')
					}
					translation.WriteString(txt)
				}
			case "x-roman":
				if err := dec.Skip(); err != nil {
					return music.LyricLine{}, false, err
				}
			default:
				// Timed word/syllable span or background vocal container span.
				spanWords, spanText, err := parseTTMLSpan(dec, beginAttr, endAttr)
				if err != nil {
					return music.LyricLine{}, false, err
				}
				if len(spanWords) > 0 {
					words = append(words, spanWords...)
				}
				if spanText != "" {
					plainText.WriteString(spanText)
				}
			}
		}
	}
}

func parseTTMLSpan(dec *xml.Decoder, beginAttr, endAttr string) ([]music.LyricWord, string, error) {
	spanStart, hasStart := parseTTMLTime(beginAttr)
	spanEnd, hasEnd := parseTTMLTime(endAttr)
	var childWords []music.LyricWord
	var text strings.Builder

	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, "", err
		}
		switch t := tok.(type) {
		case xml.EndElement:
			if t.Name.Local == "span" {
				s := text.String()
				if len(childWords) > 0 {
					return childWords, s, nil
				}
				if hasStart && strings.TrimSpace(s) != "" {
					if !hasEnd {
						spanEnd = spanStart
					}
					return []music.LyricWord{{Start: spanStart, End: spanEnd, Text: s}}, s, nil
				}
				return nil, s, nil
			}
		case xml.CharData:
			s := normalizeSpaces(string(t))
			if s == "" {
				continue
			}
			text.WriteString(s)
			if len(childWords) > 0 && strings.TrimSpace(s) == "" && !strings.HasSuffix(childWords[len(childWords)-1].Text, " ") {
				childWords[len(childWords)-1].Text += " "
			}
		case xml.StartElement:
			if t.Name.Local == "span" {
				subWords, subText, err := parseTTMLSpan(dec, xmlAttr(t.Attr, "begin"), xmlAttr(t.Attr, "end"))
				if err != nil {
					return nil, "", err
				}
				childWords = append(childWords, subWords...)
				text.WriteString(subText)
			} else if err := dec.Skip(); err != nil {
				return nil, "", err
			}
		}
	}
}

func readInnerText(dec *xml.Decoder, endLocal string) (string, error) {
	var b strings.Builder
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
			if depth == 0 && t.Name.Local == endLocal {
				return strings.TrimSpace(b.String()), nil
			}
		case xml.CharData:
			b.Write(t)
		}
	}
	return strings.TrimSpace(b.String()), nil
}

func xmlAttr(attrs []xml.Attr, local string) string {
	for _, a := range attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func normalizeSpaces(s string) string {
	if s == "" {
		return ""
	}
	if strings.TrimSpace(s) == "" {
		return " "
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", " ")
}

// parseTTMLTime parses TTML clock timestamps ("HH:MM:SS.mmm", "MM:SS.mmm",
// "SS.mmm", "12.34s", "1234ms") into milliseconds.
func parseTTMLTime(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	if msStr, ok := strings.CutSuffix(s, "ms"); ok {
		v, err := strconv.ParseFloat(msStr, 64)
		if err != nil {
			return 0, false
		}
		return int64(math.Round(v)), true
	}
	if secStr, ok := strings.CutSuffix(s, "s"); ok {
		v, err := strconv.ParseFloat(secStr, 64)
		if err != nil {
			return 0, false
		}
		return int64(math.Round(v * 1000)), true
	}
	parts := strings.Split(s, ":")
	switch len(parts) {
	case 1:
		secs, err := strconv.ParseFloat(parts[0], 64)
		if err != nil {
			return 0, false
		}
		return int64(math.Round(secs * 1000)), true
	case 2:
		mins, err1 := strconv.ParseFloat(parts[0], 64)
		secs, err2 := strconv.ParseFloat(parts[1], 64)
		if err1 != nil || err2 != nil {
			return 0, false
		}
		return int64(math.Round((mins*60 + secs) * 1000)), true
	case 3:
		hrs, err1 := strconv.ParseFloat(parts[0], 64)
		mins, err2 := strconv.ParseFloat(parts[1], 64)
		secs, err3 := strconv.ParseFloat(parts[2], 64)
		if err1 != nil || err2 != nil || err3 != nil {
			return 0, false
		}
		return int64(math.Round((hrs*3600 + mins*60 + secs) * 1000)), true
	default:
		return 0, false
	}
}
