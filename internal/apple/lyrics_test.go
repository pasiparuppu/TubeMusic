package apple

import (
	"reflect"
	"testing"
)

func TestParseTTMLTime(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"00:01.250", 1250},
		{"01:02:03.456", 3723456},
		{"12.5", 12500},
		{"12.5s", 12500},
		{"750ms", 750},
		{"02:10.000", 130000},
	}
	for _, tc := range cases {
		got, ok := parseTTMLTime(tc.in)
		if !ok || got != tc.want {
			t.Errorf("parseTTMLTime(%q) = (%d, %v), want (%d, true)", tc.in, got, ok, tc.want)
		}
	}
	if _, ok := parseTTMLTime(""); ok {
		t.Error("parseTTMLTime(\"\") unexpectedly succeeded")
	}
}

func TestParseTTMLWordSyncedAndWriters(t *testing.T) {
	ttml := `<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml"
    xmlns:ttm="http://www.w3.org/ns/ttml#metadata"
    xmlns:itunes="http://music.apple.com/lyric-ttml-internal"
    itunes:timing="Word">
  <head>
    <metadata>
      <iTunesMetadata xmlns="http://music.apple.com/lyric-ttml-internal">
        <songwriters>
          <songwriter>John Lennon</songwriter>
          <songwriter>Paul McCartney</songwriter>
        </songwriters>
      </iTunesMetadata>
    </metadata>
  </head>
  <body>
    <div begin="00:01.000" end="00:10.000">
      <p begin="00:01.200" end="00:04.500">
        <span begin="00:01.200" end="00:01.500">Hel</span><span begin="00:01.500" end="00:01.900">lo</span> <span begin="00:02.000" end="00:02.600">world</span>
        <span ttm:role="x-translation" xml:lang="fr">Bonjour le monde</span>
        <span ttm:role="x-roman">ignored romanization</span>
      </p>
      <p begin="00:05.000" end="00:08.000">Plain line without spans</p>
    </div>
  </body>
</tt>`

	lyr, err := parseTTML(ttml)
	if err != nil {
		t.Fatalf("parseTTML error: %v", err)
	}
	wantWriters := []string{"John Lennon", "Paul McCartney"}
	if !reflect.DeepEqual(lyr.Writers, wantWriters) {
		t.Fatalf("Writers = %v, want %v", lyr.Writers, wantWriters)
	}
	if len(lyr.Lines) != 2 {
		t.Fatalf("len(Lines) = %d, want 2", len(lyr.Lines))
	}

	l0 := lyr.Lines[0]
	if l0.Start != 1200 || l0.End != 4500 {
		t.Fatalf("line 0 times = [%d, %d], want [1200, 4500]", l0.Start, l0.End)
	}
	if l0.Text != "Hello world" {
		t.Fatalf("line 0 Text = %q, want %q", l0.Text, "Hello world")
	}
	if l0.Translation != "Bonjour le monde" {
		t.Fatalf("line 0 Translation = %q", l0.Translation)
	}
	if len(l0.Words) != 3 {
		t.Fatalf("line 0 Words = %+v, want 3 words", l0.Words)
	}
	if l0.Words[0].Text != "Hel" || l0.Words[1].Text != "lo " || l0.Words[2].Text != "world" {
		t.Fatalf("word texts = [%q, %q, %q]", l0.Words[0].Text, l0.Words[1].Text, l0.Words[2].Text)
	}
	if l0.Words[2].Start != 2000 || l0.Words[2].End != 2600 {
		t.Fatalf("word 2 timing = %+v", l0.Words[2])
	}

	l1 := lyr.Lines[1]
	if l1.Start != 5000 || l1.End != 8000 || l1.Text != "Plain line without spans" || len(l1.Words) != 0 {
		t.Fatalf("line 1 = %+v", l1)
	}
}
