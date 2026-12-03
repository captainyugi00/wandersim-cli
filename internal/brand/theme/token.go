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
	// Link colors links in rendered markdown.
	Link Token = "link"
	// Syntax tokens color highlighted code in answers' code blocks.
	SyntaxKeyword Token = "syntax_keyword"
	SyntaxType    Token = "syntax_type"
	SyntaxFunc    Token = "syntax_func"
	SyntaxString  Token = "syntax_string"
	SyntaxNumber  Token = "syntax_number"
	SyntaxComment Token = "syntax_comment"
)

// Sprite tokens color the pixel people in /world: a dark outline, and
// palette slots (skin, hair, shirt) that agents pick from by ID, each
// with a shade or highlight for one side.
const (
	Outline       Token = "outline"
	Skin1         Token = "skin_1"
	Skin1Shade    Token = "skin_1_shade"
	Skin2         Token = "skin_2"
	Skin2Shade    Token = "skin_2_shade"
	Skin3         Token = "skin_3"
	Skin3Shade    Token = "skin_3_shade"
	Hair1         Token = "hair_1"
	Hair1Light    Token = "hair_1_light"
	Hair2         Token = "hair_2"
	Hair2Light    Token = "hair_2_light"
	Hair3         Token = "hair_3"
	Hair3Light    Token = "hair_3_light"
	Hair4         Token = "hair_4"
	Hair4Light    Token = "hair_4_light"
	Shirt1        Token = "shirt_1"
	Shirt1Shade   Token = "shirt_1_shade"
	Shirt2        Token = "shirt_2"
	Shirt2Shade   Token = "shirt_2_shade"
	Shirt3        Token = "shirt_3"
	Shirt3Shade   Token = "shirt_3_shade"
	Shirt4        Token = "shirt_4"
	Shirt4Shade   Token = "shirt_4_shade"
	Trousers      Token = "trousers"
	TrousersShade Token = "trousers_shade"
	// Desk, DeskShade and Chair color the furniture, in values apart
	// from every shirt so a seated worker never merges with the desk.
	Desk      Token = "desk"
	DeskShade Token = "desk_shade"
	Chair     Token = "chair"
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
		Outline, Skin1, Skin1Shade, Skin2, Skin2Shade, Skin3, Skin3Shade,
		Hair1, Hair1Light, Hair2, Hair2Light, Hair3, Hair3Light, Hair4, Hair4Light,
		Shirt1, Shirt1Shade, Shirt2, Shirt2Shade, Shirt3, Shirt3Shade, Shirt4, Shirt4Shade,
		Trousers, TrousersShade, Desk, DeskShade, Chair,
		Link, SyntaxKeyword, SyntaxType, SyntaxFunc, SyntaxString, SyntaxNumber, SyntaxComment,
	}
}

// Charts returns the chart ramp in order, for series and bar colors.
func Charts() []Token { return []Token{Chart1, Chart2, Chart3, Chart4, Chart5} }
