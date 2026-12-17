package library

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/urmzd/humagen-sdk/agent/privacy"
)

// The content check a skill passes before it leaves its project (RFC 0020).
// It reads the skill's name, description, argument hint, inputs, outputs and
// instructions, and every text file of its package, and finds two things:
//
//   - personal data and secrets, with the detector every memory note
//     passes (the SDK's memory policy, which uses privacy.DefaultDetector
//     when it is given none): a finding blocks the proposal, and only an
//     edit clears it;
//   - project terms, the words that name the project it comes from: exact,
//     case-folded, whole words. A finding blocks approving the proposal
//     until the reviewer allows the word.
//
// It is deterministic: no model judges it.

// The kinds of finding.
const (
	FindingPersonal = "personal"
	FindingTerm     = "term"
)

// What a project term names (Term.Label).
const (
	TermProject    = "project"
	TermCustomer   = "customer"
	TermChannel    = "channel"
	TermMember     = "member"
	TermRepository = "repository"
)

// MaxFindings bounds what one check reports.
const MaxFindings = 50

// MaxTerms bounds the terms one check looks for.
const MaxTerms = 400

// maxTerm bounds one term, in characters.
const maxTerm = 200

// Term is one word or phrase that names a project.
type Term struct {
	Word  string `json:"word"`
	Label string `json:"label"`
}

// Finding is one thing the check found, and where.
type Finding struct {
	// Kind is FindingPersonal or FindingTerm.
	Kind string `json:"kind"`
	// Label says what was found: the detector's label (EMAIL, PHONE,
	// SECRET, ...) for personal data, or what the term names.
	Label string `json:"label"`
	// Word is a term finding's word, as the term list writes it. A
	// personal finding never repeats what it found.
	Word string `json:"word,omitempty"`
	// File is where: a package path such as SKILL.md, or a field of the
	// definition (name, description, argument_hint, inputs, outputs,
	// instructions).
	File string `json:"file"`
	// Line is the line it is on, from 1.
	Line int `json:"line"`
}

// Blocks reports whether a finding blocks a proposal: personal data always,
// a term unless allowed holds its word.
func (f Finding) Blocks(allowed []string) bool {
	return f.Kind == FindingPersonal || !slices.Contains(allowed, Fold(f.Word))
}

// Fold is a term as the check compares it.
func Fold(word string) string { return strings.ToLower(strings.Join(strings.Fields(word), " ")) }

// CleanTerms folds, bounds and deduplicates terms, dropping one shorter than
// two characters, which would match too much to mean anything.
func CleanTerms(terms []Term) []Term {
	seen := map[string]bool{}
	out := []Term{}
	for _, t := range terms {
		word := strings.Join(strings.Fields(t.Word), " ")
		folded := Fold(word)
		if utf8.RuneCountInString(folded) < 2 || utf8.RuneCountInString(folded) > maxTerm || seen[folded] {
			continue
		}
		seen[folded] = true
		out = append(out, Term{Word: word, Label: t.Label})
		if len(out) == MaxTerms {
			break
		}
	}
	return out
}

// checked is one text the check reads.
type checked struct{ file, text string }

// texts are the texts of a definition the check reads: its fields, and each
// file of its package that is text.
func (d Definition) texts() []checked {
	out := []checked{{"name", d.Name}, {"description", d.Description}, {"argument_hint", d.ArgumentHint}, {"inputs", d.Inputs}, {"outputs", d.Outputs}}
	if len(d.Files) == 0 {
		out = append(out, checked{"instructions", d.Instructions})
	}
	for _, f := range d.Files {
		if utf8.Valid(f.Data) && !bytes.ContainsRune(f.Data, 0) {
			out = append(out, checked{f.Path, string(f.Data)})
		}
	}
	return out
}

// Check is the content check of a definition against a project's terms, at
// most MaxFindings findings: personal data first, then terms, each in the
// order read. Each distinct term is reported once, at its first location.
// A term-only check that cannot report every distinct term fails closed;
// a proposal must never approve on the strength of a truncated term list.
func Check(ctx context.Context, d Definition, terms []Term) ([]Finding, error) {
	terms = CleanTerms(terms)
	detector := privacy.DefaultDetector()
	var personal, found []Finding
	seen := map[string]bool{}
	for _, c := range d.texts() {
		if c.text == "" {
			continue
		}
		spans, err := detector.Detect(ctx, c.text)
		if err != nil {
			return nil, err
		}
		for _, sp := range spans {
			f := Finding{Kind: FindingPersonal, Label: sp.Label, File: c.file, Line: lineAt(c.text, sp.Start)}
			if key := f.Kind + "\x00" + f.Label + "\x00" + f.File + "\x00" + strconv.Itoa(f.Line); !seen[key] {
				seen[key] = true
				personal = append(personal, f)
			}
		}
		folded := strings.ToLower(c.text)
		for _, t := range terms {
			if at := wordAt(folded, Fold(t.Word)); at >= 0 {
				if key := FindingTerm + "\x00" + Fold(t.Word); !seen[key] {
					seen[key] = true
					found = append(found, Finding{Kind: FindingTerm, Label: t.Label, Word: t.Word, File: c.file, Line: lineAt(folded, at)})
				}
			}
		}
	}
	out := append(personal, found...)
	if len(out) > MaxFindings {
		if len(personal) == 0 {
			return nil, fmt.Errorf("%w: the skill names more than %d distinct project terms; edit it before proposing", ErrConflict, MaxFindings)
		}
		// Personal findings already refuse any proposal, independently of
		// term allowances, so truncating their report cannot permit sharing.
		out = out[:MaxFindings]
	}
	if out == nil {
		out = []Finding{}
	}
	return out, nil
}

// lineAt is the line, from 1, that holds byte offset at of text.
func lineAt(text string, at int) int { return strings.Count(text[:min(at, len(text))], "\n") + 1 }

// wordAt is the byte offset of the first whole-word occurrence of term in
// text, both folded, or -1. Whitespace in a term matches any run of it.
func wordAt(text, term string) int {
	parts := strings.Fields(term)
	if len(parts) == 0 {
		return -1
	}
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], parts[0])
		if i < 0 {
			return -1
		}
		start := from + i
		end := start + len(parts[0])
		ok := true
		for _, p := range parts[1:] {
			rest := strings.TrimLeftFunc(text[end:], unicode.IsSpace)
			if rest == text[end:] || !strings.HasPrefix(rest, p) {
				ok = false
				break
			}
			end = len(text) - len(rest) + len(p)
		}
		if ok && boundary(text, start, true) && boundary(text, end, false) {
			return start
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		from = start + size
	}
	return -1
}

// boundary reports whether the byte offset at is a word boundary of text:
// the rune before it (before) or at it (after) is not a letter, a digit or
// an underscore.
func boundary(text string, at int, before bool) bool {
	var r rune
	if before {
		if at == 0 {
			return true
		}
		r, _ = utf8.DecodeLastRuneInString(text[:at])
	} else {
		if at >= len(text) {
			return true
		}
		r, _ = utf8.DecodeRuneInString(text[at:])
	}
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
}
