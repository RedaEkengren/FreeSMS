package site

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The published page is what the generator makes of the product as it is
// now. Change a word in the catalogue, or what the board says a car is
// waiting for, and this fails until the page is generated again -- so the
// scene cannot go on saying what the screen no longer does.
func TestThePageIsGeneratedFromTheProductAsItIs(t *testing.T) {
	for _, p := range Pages {
		got, err := Generate("../..", p)
		if err != nil {
			t.Fatalf("%s: %v", p.Source, err)
		}
		committed, err := os.ReadFile(filepath.Join("../..", p.Output))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, committed) {
			t.Errorf("%s is not what %s generates from the product today; run go run ./cmd/site", p.Output, p.Source)
		}
	}
}

// Every scene is on every page, linked to the same test: a language that
// quietly drops a scene, or keeps one whose flow changed, is a page saying
// less, or something else.
func TestEveryLanguageShowsTheSameScenes(t *testing.T) {
	tests := regexp.MustCompile(`\{\{test "([^"]+)" "([^"]+)"\}\}`)
	var first []string
	for i, p := range Pages {
		src, err := os.ReadFile(filepath.Join("../..", p.Source))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range tests.FindAllStringSubmatch(string(src), -1) {
			got = append(got, m[1]+" "+m[2])
		}
		if i == 0 {
			first = got
		} else if strings.Join(got, "\n") != strings.Join(first, "\n") {
			t.Errorf("%s shows the scenes\n%s\n%s shows\n%s", Pages[0].Source, strings.Join(first, "\n"), p.Source, strings.Join(got, "\n"))
		}
	}
}

// A root holding only a page, to see what the generator refuses.
func pageOnly(t *testing.T, page string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(Pages[0].Source)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, Pages[0].Source), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// No test that performs the scene, no scene.
func TestASceneWithoutItsTestIsNotGenerated(t *testing.T) {
	_, err := Generate(pageOnly(t, "<!doctype html>\n"+`<a href="{{test "e2e/tests/99-gone.spec.ts" "a flow nobody runs"}}">`), Pages[0])
	if err == nil || !strings.Contains(err.Error(), "99-gone") {
		t.Errorf("generated a scene whose test does not exist (err %v)", err)
	}
}

// A word the product does not have in Swedish is not put on a Swedish page
// in English.
func TestAnUntranslatedWordIsRefused(t *testing.T) {
	_, err := Generate(pageOnly(t, "<!doctype html>\n"+`{{t "A sentence no screen has ever said"}}`), Pages[0])
	if err == nil || !strings.Contains(err.Error(), "untranslated") {
		t.Errorf("an untranslated word reached the page (err %v)", err)
	}
}

// A state or a role that does not exist is a typo, not a label.
func TestAStateOrRoleThatDoesNotExistIsRefused(t *testing.T) {
	for _, page := range []string{`{{state "in_progres"}}`, `{{role "mechanic"}}`} {
		if _, err := Generate(pageOnly(t, "<!doctype html>\n"+page), Pages[0]); err == nil {
			t.Errorf("%s generated", page)
		}
	}
}

// Without JavaScript a scene shows its still frame: one caption, one
// chapter -- not every moment of it stacked on the same spot.
func TestWithoutJavaScriptASceneIsOneMoment(t *testing.T) {
	caption := regexp.MustCompile(`<div class="an-cap[^"]*"`)
	for _, p := range Pages {
		page, err := Generate("../..", p)
		if err != nil {
			t.Fatal(err)
		}
		scenes := strings.Split(string(page), `<div class="an-wrap"`)[1:]
		if len(scenes) == 0 {
			t.Fatalf("%s has no scenes", p.Output)
		}
		for i, scene := range scenes {
			shown := 0
			for _, c := range caption.FindAllString(scene, -1) {
				if !strings.Contains(c, "an-off") {
					shown++
				}
			}
			if shown != 1 {
				t.Errorf("%s, scene %d: %d captions on screen without JavaScript, want 1", p.Output, i+1, shown)
			}
		}
	}
}

// The public page never says a shop is exempt from the certified cash
// register requirement: an invoice paid on the spot in person may still
// need one (#156), and the page says to check, in every language.
func TestThePageNeverSaysAShopIsExemptFromTheCashRegisterRules(t *testing.T) {
	exempt := regexp.MustCompile(`(?i)invoiced sales are not covered|fakturerad försäljning omfattas inte|not covered by the certified cash register|omfattas inte av kravet på certifierat kassaregister`)
	check := map[string]string{"sv": "Skatteverket", "en": "Skatteverket"}
	for _, p := range Pages {
		for _, file := range []string{p.Source, p.Output} {
			b, err := os.ReadFile(filepath.Join("../..", file))
			if err != nil {
				t.Fatal(err)
			}
			if m := exempt.Find(b); m != nil {
				t.Errorf("%s says a shop is exempt: %q", file, m)
			}
			want, ok := check[p.Locale]
			if !ok {
				t.Errorf("%s is in %q, for which the test has no words to look for", file, p.Locale)
				continue
			}
			if !bytes.Contains(b, []byte(want)) {
				t.Errorf("%s does not say to check with %s", file, want)
			}
		}
	}
}

// The public page says what CLAUDE.md decided about hosting (#95): running
// it yourself is free under AGPL-3.0, and a paid hosted service exists for
// a workshop that would rather not -- never that there is none, in any
// language.
func TestThePageSaysSelfHostingIsFreeAndHostingIsPaid(t *testing.T) {
	none := regexp.MustCompile(`(?i)no hosted service|ingen hostad tjänst`)
	hosted := map[string]string{"sv": "hostad tjänst mot betalning", "en": "paid hosted service"}
	for _, p := range Pages {
		for _, file := range []string{p.Source, p.Output} {
			b, err := os.ReadFile(filepath.Join("../..", file))
			if err != nil {
				t.Fatal(err)
			}
			if m := none.Find(b); m != nil {
				t.Errorf("%s says there is no hosted service: %q", file, m)
			}
			want, ok := hosted[p.Locale]
			if !ok {
				t.Errorf("%s is in %q, for which the test has no words to look for", file, p.Locale)
				continue
			}
			if !bytes.Contains(b, []byte(want)) || !bytes.Contains(b, []byte("AGPL-3.0")) {
				t.Errorf("%s does not say self-hosting is free under AGPL-3.0 and a %q exists", file, want)
			}
		}
	}
}

// Each part says how many flows it has in three places: on the index card,
// on the phone's "all flows" button and in its list. All three are the
// number of scenes the part really has, and every scene is in the list, so
// a scene added to one place and not the others fails here.
func TestEachPartCountsTheScenesItHas(t *testing.T) {
	part := regexp.MustCompile(`(?s)<section class="part (m-[a-z]+)" id="[a-z]+">(.*?)</section>`)
	scene := regexp.MustCompile(`<article class="scene" id="([a-z]+-\d\d)">`)
	railLink := regexp.MustCompile(`<li><a href="#([a-z]+-\d\d)">`)
	toggle := regexp.MustCompile(`class="rail-toggle" hidden>[^<]*<span>\((\d+)\)</span>`)
	for _, p := range Pages {
		out, err := os.ReadFile(filepath.Join("../..", p.Output))
		if err != nil {
			t.Fatal(err)
		}
		parts := part.FindAllSubmatch(out, -1)
		if len(parts) != 4 {
			t.Fatalf("%s has %d parts, want 4", p.Output, len(parts))
		}
		for _, m := range parts {
			class, body := string(m[1]), m[2]
			var scenes, links []string
			for _, s := range scene.FindAllSubmatch(body, -1) {
				scenes = append(scenes, string(s[1]))
			}
			for _, l := range railLink.FindAllSubmatch(body, -1) {
				links = append(links, string(l[1]))
			}
			if strings.Join(scenes, " ") != strings.Join(links, " ") {
				t.Errorf("%s %s: the list links to %v but the scenes are %v", p.Output, class, links, scenes)
			}
			n := strconv.Itoa(len(scenes))
			if tg := toggle.FindSubmatch(body); tg == nil || string(tg[1]) != n {
				t.Errorf("%s %s: the \"all flows\" button does not say %s", p.Output, class, n)
			}
			card := regexp.MustCompile(`<li class="` + class + `">.*?<span class="n">(\d+) `).FindSubmatch(out)
			if card == nil || string(card[1]) != n {
				t.Errorf("%s %s: the index card does not say %s flows", p.Output, class, n)
			}
		}
	}
}
