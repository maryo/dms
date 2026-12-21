package dms

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
)

// cues makes subtitles of the lines, each its own cue.
func cues(lines ...string) []byte {
	var b strings.Builder
	for i, l := range lines {
		fmt.Fprintf(&b, "%d\n00:00:%02d,000 --> 00:00:%02d,500\n<i>%s</i>\n\n", i+1, i%60, i%60, l)
	}
	return []byte(b.String())
}

func TestSubtitleLanguage(t *testing.T) {
	cs := cues(
		"V předchozím díle jsme viděli, jak se všechno pokazilo.",
		"Nevím, co tady děláš, ale měl bys odsud rychle zmizet.",
		"Řekla mi, že se vrátí ještě před setměním.",
		"Kde jsi byl celou noc? Hledali jsme tě všude.",
		"Ten rukopis existuje a někdo ho chce za každou cenu získat.",
		"Nemůžeme jít na policii, nikdo by nám nevěřil.",
		"Proč by nás někdo sledoval? To je přece nesmysl.",
		"Musíme najít Jessicu dřív, než to udělají oni.",
		"Zavolej mi, až budeš vědět víc. Budu čekat u telefonu.",
		"Tohle všechno začalo mnohem dřív, než si myslíš.",
		"Děti si hrají na zahradě a nic netuší.",
		"Kolik lidí o tom ještě ví? Kdo další je v nebezpečí?",
		"Zítra ráno odjíždíme vlakem do Londýna.",
		"Nejsem si jistý, jestli mu můžeme věřit.",
		"Říkal jsem ti, že to dobře nedopadne.",
		"Vezmi si kabát, venku je zima a prší.",
		"Potřebuju, abys mi teď pozorně naslouchala.",
		"Všechno, co jsem udělal, jsem udělal kvůli rodině.",
		"Otevřete ty dveře, nebo je vyrazíme!",
		"Viděl jsi ho někdy předtím? Pamatuješ si jeho tvář?",
	)
	cs = append(cs, cs...)
	cs = append(cs, cs...)
	if l, _, _ := subtitleLanguage(cs); l != canonicalLanguage("cze") {
		t.Errorf("Czech told as %q", l)
	}
	en := cues(
		"Previously on the show, everything went wrong.",
		"I don't know what you're doing here, but you should leave.",
		"She told me she would be back before dark.",
		"Where have you been all night? We looked everywhere.",
		"The manuscript exists, and someone wants it at any cost.",
		"We can't go to the police, nobody would believe us.",
		"Why would anyone follow us? That makes no sense.",
		"We have to find Jessica before they do.",
		"Call me when you know more. I'll be waiting by the phone.",
		"All of this started much earlier than you think.",
		"The children are playing in the garden, unaware.",
		"How many people know about it? Who else is in danger?",
		"Tomorrow morning we're taking the train to London.",
		"I'm not sure we can trust him.",
		"I told you it wouldn't end well.",
		"Take your coat, it's cold and raining outside.",
		"I need you to listen to me very carefully now.",
		"Everything I did, I did for my family.",
		"Open the door, or we'll break it down!",
		"Have you seen him before? Do you remember his face?",
	)
	en = append(en, en...)
	en = append(en, en...)
	if l, _, _ := subtitleLanguage(en); l != canonicalLanguage("eng") {
		t.Errorf("English told as %q", l)
	}
	if l, _, _ := subtitleLanguage(cues("OK")); l != "" {
		t.Errorf("two letters told as %q", l)
	}
}

// Only languages the profile prefers subtitles in are kept.
func TestTextLanguagePreferred(t *testing.T) {
	cs := cues(
		"V předchozím díle jsme viděli, jak se všechno pokazilo.",
		"Nevím, co tady děláš, ale měl bys odsud rychle zmizet.",
		"Řekla mi, že se vrátí ještě před setměním.",
		"Kde jsi byl celou noc? Hledali jsme tě všude.",
		"Ten rukopis existuje a někdo ho chce za každou cenu získat.",
		"Nemůžeme jít na policii, nikdo by nám nevěřil.",
		"Proč by nás někdo sledoval? To je přece nesmysl.",
		"Musíme najít Jessicu dřív, než to udělají oni.",
		"Zavolej mi, až budeš vědět víc. Budu čekat u telefonu.",
		"Tohle všechno začalo mnohem dřív, než si myslíš.",
		"Děti si hrají na zahradě a nic netuší.",
		"Kolik lidí o tom ještě ví? Kdo další je v nebezpečí?",
		"Zítra ráno odjíždíme vlakem do Londýna.",
		"Nejsem si jistý, jestli mu můžeme věřit.",
		"Říkal jsem ti, že to dobře nedopadne.",
		"Vezmi si kabát, venku je zima a prší.",
		"Potřebuju, abys mi teď pozorně naslouchala.",
		"Všechno, co jsem udělal, jsem udělal kvůli rodině.",
		"Otevřete ty dveře, nebo je vyrazíme!",
		"Viděl jsi ho někdy předtím? Pamatuješ si jeho tvář?",
	)
	cs = append(cs, cs...)
	cs = append(cs, cs...)
	s := &Server{FS: fstest.MapFS{"show/e1.mkv": {Data: []byte("x")}, "show/e1.srt": {Data: cs}}}
	got := func(langs ...string) string {
		var l []string
		for _, c := range s.captionsFor("show/e1.mkv", false, &Profile{PreferredSubtitleLanguages: langs}) {
			l = append(l, c.Language)
		}
		return strings.Join(l, ",")
	}
	if l := got("cze", "eng"); l != canonicalLanguage("cze") {
		t.Errorf("preferring Czech: %q", l)
	}
	if l := got("eng"); l != "" {
		t.Errorf("preferring English alone: %q", l)
	}
}
