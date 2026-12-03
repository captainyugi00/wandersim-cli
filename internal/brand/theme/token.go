package theme

// Token names a semantic color. The set mirrors the site's CSS custom
// properties, plus a few terminal roles defined as references in data.
type Token string

// Tokens every theme must define after inheritance and references resolve.
const (
	Background          Token = "background"
	Foreground          Token = "foreground"
	Card                Token = "card"
	Muted               Token = "muted"
	MutedForeground     Token = "muted_foreground"
	Faint               Token = "faint"
	Accent              Token = "accent"
	Primary             Token = "primary"
	PrimaryForeground   Token = "primary_foreground"
	Border              Token = "border"
	Input               Token = "input"
	Destructive         Token = "destructive"
	Stream              Token = "stream"
	StreamWord          Token = "stream_word"
	StreamPacket        Token = "stream_packet"
	Chart1              Token = "chart_1"
	Chart2              Token = "chart_2"
	Chart3              Token = "chart_3"
	Chart4              Token = "chart_4"
	Chart5              Token = "chart_5"
	Success             Token = "success"
	Warning             Token = "warning"
	Thinking            Token = "thinking"
	Selection           Token = "selection"
	SelectionForeground Token = "selection_foreground"
	// DiffAdded and DiffRemoved color the lines a diff adds and removes.
	DiffAdded   Token = "diff_added"
	DiffRemoved Token = "diff_removed"
)

// Required lists every token a resolved theme must have.
func Required() []Token {
	return []Token{
		Background, Foreground, Card, Muted, MutedForeground, Faint, Accent,
		Primary, PrimaryForeground, Border, Input, Destructive,
		Stream, StreamWord, StreamPacket,
		Chart1, Chart2, Chart3, Chart4, Chart5,
		Success, Warning, Thinking, Selection, SelectionForeground,
		DiffAdded, DiffRemoved,
	}
}

// Charts returns the chart ramp in order, for series and bar colors.
func Charts() []Token { return []Token{Chart1, Chart2, Chart3, Chart4, Chart5} }
