package contract

import (
	"reflect"
	"strings"
	"testing"
)

func everyChoice(values ...string) []AgentOptions {
	choices := []AgentOptions{{}}
	for at := range new(AgentOptions).EachOption() {
		var longer []AgentOptions
		for _, choice := range choices {
			for _, value := range values {
				*choice.EachOption()[at].Value = value
				longer = append(longer, choice)
			}
		}
		choices = longer
	}
	return choices
}

func TestOneRuleSaysWhichOptionsWin(t *testing.T) {
	const notSent = "not sent"
	merged := func(base, over AgentOptions) AgentOptions {
		if over.Harness != "" && over.Harness != base.Harness {
			return over
		}
		for at, option := range over.EachOption() {
			if *option.Value != "" {
				*base.EachOption()[at].Value = *option.Value
			}
		}
		return base
	}
	changed := func(base, sent AgentOptions) AgentOptions {
		if sent.Harness != notSent && sent.Harness != base.Harness {
			base = AgentOptions{Harness: sent.Harness}
		}
		for at, option := range sent.EachOption() {
			if *option.Value != notSent {
				*base.EachOption()[at].Value = *option.Value
			}
		}
		return base
	}
	pointer := func(value string) *string {
		if value == notSent {
			return nil
		}
		return &value
	}
	for _, base := range everyChoice("", "a", "b") {
		for _, over := range everyChoice("", "a", "b") {
			if got, want := MergeAgentOptions(base, over), merged(base, over); got != want {
				t.Fatalf("%+v over %+v = %+v, want %+v", over, base, got, want)
			}
		}
		for _, sent := range everyChoice(notSent, "", "a", "b") {
			changes := AgentOptionChanges{pointer(sent.Harness), pointer(sent.Model), pointer(sent.Effort), pointer(sent.Advisor)}
			if got, want := changes.Apply(base), changed(base, sent); got != want {
				t.Fatalf("%+v on %+v = %+v, want %+v", sent, base, got, want)
			}
		}
	}
}

func TestEachOptionIsInEachList(t *testing.T) {
	options := reflect.TypeFor[AgentOptions]()
	changes := reflect.TypeFor[AgentOptionChanges]()
	list := new(AgentOptions).EachOption()
	if len(list) != options.NumField() || changes.NumField() != options.NumField() {
		t.Fatalf("%d options, %d in the list, %d in the changes", options.NumField(), len(list), changes.NumField())
	}
	for i, option := range list {
		field := options.Field(i)
		for _, format := range []string{"json", "yaml"} {
			if key, _, _ := strings.Cut(field.Tag.Get(format), ","); key != option.Name {
				t.Errorf("%s is %q in the list and %q in %s", field.Name, option.Name, key, format)
			}
		}
		if changes.Field(i).Name != field.Name {
			t.Errorf("change %d is %s, want %s", i, changes.Field(i).Name, field.Name)
		}

		var one AgentOptions
		*one.EachOption()[i].Value = "x"
		if got := reflect.ValueOf(one).Field(i).String(); got != "x" {
			t.Errorf("the list sets another field than %s", field.Name)
		}
		if got := MergeAgentOptions(AgentOptions{}, one); got != one {
			t.Errorf("a merge loses the %s: %+v", option.Name, got)
		}
		var change AgentOptionChanges
		reflect.ValueOf(&change).Elem().Field(i).Set(reflect.ValueOf(new("")))
		if got := change.Apply(one); got != (AgentOptions{}) {
			t.Errorf("an empty %s does not clear the saved one: %+v", option.Name, got)
		}
		if got := AgentOptionsFrom(func(name string) string {
			for _, variable := range AgentOptionEnvironment(one) {
				if variable.Name == name {
					return variable.Value
				}
			}
			return ""
		}); got != one {
			t.Errorf("a step loses the %s: %+v", option.Name, got)
		}

		file := "---\nharness: claude\n" + option.Name + ": high\n---\nGo.\n"
		if i > 0 {
			if agent, err := ParseAgent("a", file); err != nil || *agent.EachOption()[i].Value != "high" {
				t.Errorf("an agent file loses the %s: %+v, err = %v", option.Name, agent, err)
			}
		}
	}
}

func TestTheColumnOfTheOptions(t *testing.T) {
	options := AgentOptions{Harness: "claude", Effort: "high"}
	column, err := EncodeAgentOptions(options)
	if err != nil || column != `{"harness":"claude","effort":"high"}` {
		t.Fatalf("column = %q, err = %v", column, err)
	}
	if none, err := EncodeAgentOptions(AgentOptions{}); err != nil || none != "" {
		t.Errorf("no options = %q, err = %v", none, err)
	}
	for name, test := range map[string]struct {
		column string
		want   AgentOptions
	}{
		"no options":                       {"", AgentOptions{}},
		"what the encoder wrote":           {column, options},
		"a key that this Jidoka lacks":     {`{"model":"opus","mood":"calm"}`, AgentOptions{Model: "opus"}},
		"a value that the harness refuses": {`{"harness":"claude","effort":"ultra"}`, AgentOptions{Harness: "claude", Effort: "ultra"}},
	} {
		if got, err := DecodeAgentOptions(test.column); err != nil || got != test.want {
			t.Errorf("%s: options = %+v, err = %v, want %+v", name, got, err, test.want)
		}
	}
	for _, damaged := range []string{`{"harness":"cla`, `claude`, `{"effort":3}`} {
		if got, err := DecodeAgentOptions(damaged); err == nil || !strings.Contains(err.Error(), "decode the agent options") || got != (AgentOptions{}) {
			t.Errorf("%s: options = %+v, err = %v", damaged, got, err)
		}
	}
}
