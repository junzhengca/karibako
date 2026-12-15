package dashboard

import (
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"testing"
)

type element struct {
	name   string
	attrs  map[string]string
	parent *element
}

func (e *element) inside(name string) bool {
	for p := e.parent; p != nil; p = p.parent {
		if p.name == name {
			return true
		}
	}
	return false
}

// parseHTML reads an embedded page with the lenient XML decoder, which is enough for the hand-written pages here.
func parseHTML(t *testing.T, name string) []*element {
	t.Helper()
	data, err := fs.ReadFile(files, "web/"+name)
	if err != nil {
		t.Fatal(err)
	}
	d := xml.NewDecoder(strings.NewReader(string(data)))
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity
	var all []*element
	var open *element
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return all
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			e := &element{name: strings.ToLower(tok.Name.Local), attrs: map[string]string{}, parent: open}
			for _, a := range tok.Attr {
				e.attrs[strings.ToLower(a.Name.Local)] = a.Value
			}
			all = append(all, e)
			open = e
		case xml.EndElement:
			if open != nil {
				open = open.parent
			}
		}
	}
}

func TestPagesMeetAccessibilityBasics(t *testing.T) {
	pages, err := fs.Glob(files, "web/*.html")
	if err != nil || len(pages) == 0 {
		t.Fatalf("pages %v: %v", pages, err)
	}
	for _, page := range pages {
		page = strings.TrimPrefix(page, "web/")
		t.Run(page, func(t *testing.T) {
			all := parseHTML(t, page)
			count := map[string]int{}
			ids := map[string]bool{}
			labelFor := map[string]bool{}
			for _, e := range all {
				count[e.name]++
				if id := e.attrs["id"]; id != "" {
					if ids[id] {
						t.Errorf("duplicate id %q", id)
					}
					ids[id] = true
				}
				if e.name == "label" && e.attrs["for"] != "" {
					labelFor[e.attrs["for"]] = true
				}
				if v, ok := e.attrs["tabindex"]; ok {
					if n, err := strconv.Atoi(v); err != nil || n > 0 {
						t.Errorf("<%s> has tabindex=%q; only 0 and -1 keep the reading order", e.name, v)
					}
				}
				if e.attrs["role"] == "status" || e.attrs["role"] == "log" || e.attrs["aria-live"] != "" {
					count["live region"]++
				}
			}
			if lang := all[0].attrs["lang"]; all[0].name != "html" || lang == "" {
				t.Errorf("root <%s> lang=%q, want <html lang>", all[0].name, lang)
			}
			for _, want := range []string{"title", "header", "main", "h1", "live region"} {
				if count[want] == 0 {
					t.Errorf("missing %s", want)
				}
			}
			if count["main"] > 1 || count["h1"] > 1 {
				t.Errorf("%d main and %d h1, want one each", count["main"], count["h1"])
			}
			for _, e := range all {
				switch e.name {
				case "input", "select", "textarea":
					if !e.inside("label") && !labelFor[e.attrs["id"]] && e.attrs["aria-label"] == "" && e.attrs["aria-labelledby"] == "" {
						t.Errorf("<%s id=%q> has no label", e.name, e.attrs["id"])
					}
				case "table", "dialog", "form":
					// A form is a landmark only when it has a role, such as search.
					if (e.name != "form" || e.attrs["role"] != "") && e.attrs["aria-label"] == "" && e.attrs["aria-labelledby"] == "" {
						t.Errorf("<%s id=%q> has no accessible name", e.name, e.attrs["id"])
					}
				case "th":
					if e.inside("thead") && e.attrs["scope"] == "" {
						t.Errorf("column header without scope")
					}
				case "a":
					// "#" is the fleet route; other fragments must name an element.
					if href := e.attrs["href"]; strings.HasPrefix(href, "#") && href != "#" && !ids[strings.TrimPrefix(href, "#")] {
						t.Errorf("link to missing target %q", href)
					}
				}
				for _, ref := range []string{"aria-labelledby", "aria-describedby"} {
					for _, id := range strings.Fields(e.attrs[ref]) {
						if !ids[id] {
							t.Errorf("<%s> %s refers to missing id %q", e.name, ref, id)
						}
					}
				}
			}
		})
	}
}
