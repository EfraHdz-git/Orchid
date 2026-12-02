package event

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Question is one structured question an agent asks (Claude Code's
// AskUserQuestion). Answers are always among its option labels: Owlid never
// injects free text into a session (principle P7).
type Question struct {
	Question    string   `json:"question"`
	Header      string   `json:"header,omitempty"`
	Options     []string `json:"options"`
	MultiSelect bool     `json:"multi_select,omitempty"`
}

// MultiSep joins the labels of a multi-select answer.
const MultiSep = ", "

// ValidAnswers checks that every question is answered with its own labels
// (one label, or for multi-select one or more distinct labels), and that
// nothing else is answered.
func ValidAnswers(qs []Question, answers map[string]string) error {
	if len(qs) == 0 {
		return errors.New("no questions to answer")
	}
	if len(answers) != len(qs) {
		return fmt.Errorf("%d answers for %d questions", len(answers), len(qs))
	}
	for _, q := range qs {
		a, ok := answers[q.Question]
		if !ok {
			return fmt.Errorf("question %q is not answered", q.Question)
		}
		picked := []string{a}
		if q.MultiSelect {
			picked = strings.Split(a, MultiSep)
		}
		seen := map[string]bool{}
		for _, p := range picked {
			if !slices.Contains(q.Options, p) || seen[p] {
				return fmt.Errorf("%q is not an option of %q", p, q.Question)
			}
			seen[p] = true
		}
	}
	return nil
}

// QuestionText renders questions and options as one line each, for people
// and for the lead agent.
func QuestionText(qs []Question) string {
	var b strings.Builder
	for i, q := range qs {
		if i > 0 {
			b.WriteByte('\n')
		}
		kind := "one of"
		if q.MultiSelect {
			kind = "any of"
		}
		fmt.Fprintf(&b, "%s [%s: %s]", q.Question, kind, strings.Join(q.Options, " | "))
	}
	return b.String()
}

// WithAnswers returns the agent's tool input with an "answers" map added,
// which is how Claude Code takes a hook's answers to AskUserQuestion.
func WithAnswers(input json.RawMessage, answers map[string]string) (json.RawMessage, error) {
	var m map[string]any
	if err := json.Unmarshal(input, &m); err != nil || m == nil {
		return nil, errors.New("tool input is not an object")
	}
	m["answers"] = answers
	return json.Marshal(m)
}

// Target is what an action is about, for one-line listings: the command,
// else the paths and URLs, else the questions asked.
func (n Normalized) Target() string {
	switch {
	case n.Command != "":
		return n.Command
	case len(n.Paths)+len(n.URLs) > 0:
		return strings.Join(append(slices.Clone(n.Paths), n.URLs...), " ")
	case len(n.Questions) > 0:
		return QuestionText(n.Questions)
	}
	return ""
}
