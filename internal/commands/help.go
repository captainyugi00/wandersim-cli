package commands

import "context"

// HelpName is the help command's name.
const HelpName Name = "help"

// Help lists commands, or describes one. specs is read when it runs, so
// help can sit in the set it describes.
func Help(specs func() []Spec) Command {
	return Func{N: HelpName, F: func(_ context.Context, spec Spec, inv Invocation) Outcome {
		want := Name(inv.Arg(spec, "command"))
		var rows []Row
		for _, s := range specs() {
			switch {
			case want == "":
				rows = append(rows, Row{Key: s.Usage(), Value: s.Description})
			case s.Name == want:
				rows = append(rows, Row{Key: s.Usage(), Value: s.Description})
				for _, a := range s.Args {
					rows = append(rows, Row{Key: "  " + a.Name, Value: a.Description})
				}
			}
		}
		if len(rows) == 0 {
			return Notice{Text: (&Error{Name: want, Err: ErrUnknown}).Error()}
		}
		return Listing{Rows: rows}
	}}
}
