package static

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The page builds markup from node replies. Every value that enters markup
// must pass escapeHtml, so a hostile node cannot put a tag in the page that
// holds the unlocked wallet. This is a line check, not a JavaScript parser:
// it holds the page to a shape it can judge - every markup statement on one
// line ending in ';', its operands string literals, the accumulator `html`
// or escapeHtml(...) - and refuses anything else.

var (
	markupSink    = regexp.MustCompile(`\.innerHTML\s*(\+=|=)([^=]|$)`)
	markupAccum   = regexp.MustCompile(`(?:^|[^\w.$])html\s*(\+=|=)([^=]|$)`)
	forbiddenSink = regexp.MustCompile(`insertAdjacentHTML|outerHTML|document\.write|createContextualFragment`)
	unsafeAttr    = regexp.MustCompile(`\son[a-z]+\s*=|\shref\s*=|\ssrc\s*=`)
)

const escapeHelper = `return String(t).replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));`

// operands splits a statement's right-hand side at its top-level '+', with
// string literals removed; each `${...}` of a template literal is an operand
// of its own. ok is false where the line cannot be judged.
func operands(rhs string) (ops []string, ok bool) {
	var cur strings.Builder
	depth := 0
	for i := 0; i < len(rhs); i++ {
		c := rhs[i]
		switch {
		case c == '\'' || c == '"':
			j := i + 1
			for ; j < len(rhs) && rhs[j] != c; j++ {
				if rhs[j] == '\\' {
					j++
				}
			}
			if j >= len(rhs) {
				return nil, false
			}
			i = j
		case c == '`':
			j := i + 1
			for ; j < len(rhs) && rhs[j] != '`'; j++ {
				if rhs[j] == '\\' {
					j++
					continue
				}
				if rhs[j] == '$' && j+1 < len(rhs) && rhs[j+1] == '{' {
					d, k := 1, j+2
					for ; k < len(rhs) && d > 0; k++ {
						switch rhs[k] {
						case '{':
							d++
						case '}':
							d--
						}
					}
					if d != 0 {
						return nil, false
					}
					ops = append(ops, rhs[j+2:k-1])
					j = k - 1
				}
			}
			if j >= len(rhs) {
				return nil, false
			}
			i = j
		case c == '/':
			return nil, false // a regular expression or a comment: not judged
		case c == '(' || c == '[' || c == '{':
			depth++
			cur.WriteByte(c)
		case c == ')' || c == ']' || c == '}':
			depth--
			cur.WriteByte(c)
		case depth == 0 && (c == '?' || c == ':' || c == ','):
			return nil, false // a ternary or a sequence at the top
		case depth == 0 && c == '+':
			ops = append(ops, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(ops, cur.String()), depth == 0
}

// escaped reports whether op is exactly one escapeHtml(...) call.
func escaped(op string) bool {
	if !strings.HasPrefix(op, "escapeHtml(") || !strings.HasSuffix(op, ")") {
		return false
	}
	depth := 0
	for i, c := range op {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && i != len(op)-1 {
				return false // escapeHtml(a) + ... or escapeHtml(a).x
			}
		}
	}
	return depth == 0
}

func markupRefusals(src string) []string {
	var refusals []string
	for n, line := range strings.Split(src, "\n") {
		at := func(why string) {
			refusals = append(refusals, "line "+strconv.Itoa(n+1)+": "+why+": "+strings.TrimSpace(line))
		}
		if forbiddenSink.MatchString(line) {
			at("markup sink other than innerHTML")
			continue
		}
		loc := markupSink.FindStringSubmatchIndex(line)
		if loc == nil {
			loc = markupAccum.FindStringSubmatchIndex(line)
		}
		if loc == nil {
			continue
		}
		rhs := strings.TrimSpace(line[loc[3]:])
		if !strings.HasSuffix(rhs, ";") {
			at("markup statement not on one line ending in ';'")
			continue
		}
		if unsafeAttr.MatchString(rhs) {
			at("markup with an event handler, href or src attribute")
			continue
		}
		ops, ok := operands(strings.TrimSuffix(rhs, ";"))
		if !ok {
			at("markup statement the check cannot judge")
			continue
		}
		for _, op := range ops {
			op = strings.TrimSpace(op)
			if op != "" && op != "html" && !escaped(op) {
				at("unescaped value " + op)
				break
			}
		}
	}
	return refusals
}

func TestPageWritesValuesIntoMarkupOnlyEscaped(t *testing.T) {
	for _, file := range []string{"index.html", "wallet.js", "sale-sign.html", "sale-sign.js"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range markupRefusals(string(b)) {
			t.Errorf("%s %s", file, r)
		}
	}
	script, _ := os.ReadFile("wallet.js")
	if !strings.Contains(string(script), escapeHelper) {
		t.Error("wallet.js: escapeHtml no longer escapes & < > \" '")
	}
}

// The check itself refuses what it is for.
func TestMarkupCheckRefusesUnescapedValues(t *testing.T) {
	for _, bad := range []string{
		`el.innerHTML = '<td>' + p.ip + '</td>';`,
		"html += `<td>${p.ip}</td>`;",
		`html += '<td>' + (p.ok ? 'a' : p.ip) + '</td>';`,
		`html += '<td>' + escapeHtml(p.a) + p.b + '</td>';`,
		`html += '<td>' + escapeHtml(p.a).trim() + '</td>';`,
		`if (p.ok) html += '<b>' + p.ip + '</b>';`,
		`let html = rows.map(r => '<td>' + r + '</td>').join('');`,
		`el.innerHTML = parts.join(' ');`,
		`html += '<td>' +`,
		`html += x.replace(/'/g, '');`,
		`html += '<a href="' + escapeHtml(u) + '">';`,
		`el.insertAdjacentHTML('beforeend', '<b>');`,
	} {
		if len(markupRefusals(bad)) == 0 {
			t.Errorf("not refused: %s", bad)
		}
	}
	for _, good := range []string{
		`el.innerHTML = '<p>None</p>';`,
		`html += '<td style="color:' + escapeHtml(c) + ';">' + escapeHtml(p.ip) + '</td>';`,
		"html += `<td>${escapeHtml(p.ip)}</td>`;",
		`el.innerHTML = html;`,
		`if (html === '') return;`,
	} {
		if r := markupRefusals(good); len(r) != 0 {
			t.Errorf("refused: %v", r)
		}
	}
}
