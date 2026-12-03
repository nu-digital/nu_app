// Package recall は、応答の前にコードが決定的に「想起」を組み立てる（Context Builder。docs/design/nul-evolution.md §3-A）。
// 検索語の抽出・候補の採点・並べ替えは純粋な関数で、LLMを呼ばない（API費用ゼロ）。素材は**公開チャンネルのログだけ**（Sourceの契約）。
package recall

import (
	"strings"
	"unicode"
)

type runeClass int

const (
	clsOther runeClass = iota
	clsKanji
	clsKatakana
	clsLatin
	clsHiragana
)

func classify(r rune) runeClass {
	switch {
	case unicode.Is(unicode.Han, r) || r == '々':
		return clsKanji
	case unicode.Is(unicode.Katakana, r) || r == 'ー':
		return clsKatakana
	case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
		return clsLatin
	case unicode.Is(unicode.Hiragana, r):
		return clsHiragana
	}
	return clsOther
}

// 話題にならない語（頻出の漢字語・カタカナ語）。頻度でも落とす（Build）が、明らかなものは最初から外す。
var stopTerms = map[string]bool{
	"今日": true, "明日": true, "昨日": true, "今回": true, "前回": true, "自分": true, "問題": true, "確認": true, "お願い": true,
	"大丈夫": true, "ありがとう": true, "了解": true, "お疲れ": true, "よろしく": true, "メンション": true, "ぬる": true,
	"the": true, "and": true, "you": true, "http": true, "https": true, "com": true, "www": true,
}

// Term は検索語と、重み（長く特徴的な語ほど大きい）。
type Term struct {
	Text   string
	Weight float64
}

const maxTerms = 6

// ExtractTerms は文から検索語を規則で取り出す（形態素解析器は使わない）: 鉤括弧の語・カタカナ語・漢字の連続（2字以上）・英数字（2字以上）。
func ExtractTerms(text string) []Term {
	var out []Term
	seen := map[string]bool{}
	add := func(s string, w float64) {
		s = strings.TrimSpace(s)
		key := strings.ToLower(s)
		if s == "" || seen[key] || stopTerms[key] {
			return
		}
		seen[key] = true
		out = append(out, Term{Text: s, Weight: w})
	}
	rs := []rune(text)
	// 鉤括弧の語は、書き手が「名前」として示したものなので重い
	for i := 0; i < len(rs); i++ {
		if rs[i] == '「' || rs[i] == '『' {
			for j := i + 1; j < len(rs) && j-i <= 21; j++ {
				if rs[j] == '」' || rs[j] == '』' {
					if j-i-1 >= 2 {
						add(string(rs[i+1:j]), 1.5)
					}
					i = j
					break
				}
			}
		}
	}
	i := 0
	for i < len(rs) {
		c := classify(rs[i])
		if c == clsOther || c == clsHiragana {
			i++
			continue
		}
		j := i
		for j < len(rs) && classify(rs[j]) == c {
			j++
		}
		n := j - i
		if n >= 2 {
			w := float64(n) / 3
			if w > 1.2 {
				w = 1.2
			}
			if c == clsLatin && n < 3 {
				w *= 0.5
			}
			add(string(rs[i:j]), w)
		}
		i = j
	}
	// 重い順に最大 maxTerms
	for a := 1; a < len(out); a++ {
		for b := a; b > 0 && out[b].Weight > out[b-1].Weight; b-- {
			out[b], out[b-1] = out[b-1], out[b]
		}
	}
	if len(out) > maxTerms {
		out = out[:maxTerms]
	}
	return out
}
