// Command showcase renders every brand component in one theme, for visual
// review against wandersim.lol. Development tool; not shipped.
//
//	go run ./tools/showcase -theme forest
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/glyph"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
)

func main() {
	name := flag.String("theme", "mono", "theme to render")
	width := flag.Int("width", defaultWidth, "render width")
	ascii := flag.Bool("ascii", false, "use the ASCII glyph set")
	flag.Parse()
	if err := run(theme.Name(*name), *width, !*ascii); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(name theme.Name, width int, unicode bool) error {
	themes, err := theme.Load(assets.FS(), theme.Dir, name)
	if err != nil {
		return err
	}
	reg, err := theme.NewRegistry(themes)
	if err != nil {
		return err
	}
	th, ok := reg.Get(name)
	if !ok {
		return fmt.Errorf("unknown theme %q (have %v)", name, reg.Keys())
	}
	sets, err := glyph.Load(assets.FS())
	if err != nil {
		return err
	}
	k := kit.New(th, sets.Pick(unicode))
	inner := width - 2*len(" ")

	blocks := []string{
		k.Wordmark("wandersim", true),
		k.Section("connect"),
		k.Paint(kit.ToneStrong, "Tell it where. Get the code."),
		k.Bullets("Streaming and tool calls work as they do with OpenAI", "One key for all 22 models"),
		k.Window("~ wandersim init", k.Prompt("wandersim init")+"\n\n"+k.Select(kit.Select{
			Question: "Where will you use it?", Hint: "↑↓ enter, or click",
			Options: []kit.Option{{Label: "Python", Detail: "OpenAI SDK"}, {Label: "Node", Detail: "OpenAI SDK"}, {Label: "curl"}, {Label: "Aider"}},
			Width:   inner - windowInset,
		}), inner),
		k.Section("models"),
		k.Tree([]kit.Node{
			{Label: "abliterated/", Suffix: k.Paint(kit.ToneMuted, "(10)"), Open: true, Children: []kit.Node{
				{Label: "deepseek-v4.1-flash-abliterated", Suffix: k.Chip("abliterated", kit.Filled) + "  " + k.Bar(sampleCheap, sampleBarWidth)},
				{Label: "glm-5.3-abliterated", Suffix: k.Chip("abliterated", kit.Filled) + "  " + k.Bar(samplePricey, sampleBarWidth)},
				{Label: "glm-5.4-uncensored", Suffix: k.Chip("uncensored", kit.Filled) + " " + k.Chip("promo", kit.Outline)},
			}},
			{Label: "deepseek/", Suffix: k.Paint(kit.ToneMuted, "(3)"), Children: []kit.Node{{Label: "x"}}},
			{Label: "kimi/", Suffix: k.Paint(kit.ToneMuted, "(4)"), Children: []kit.Node{{Label: "x"}}},
		}),
		k.Window("receipt", k.Receipt([]kit.ReceiptRow{
			{Key: "top-up", Value: "$10.00"},
			{Key: "bonus +10%", Note: "(running now)", Value: "+ $1.00"},
			{Key: "credit", Value: "$11.00", Strong: true},
			{Rule: true},
		}, inner-windowInset), inner),
		k.Button("open your dashboard", kit.Filled) + "  " + k.Button("see the models", kit.Outline),
		strings.Join([]string{
			k.Paint(kit.ToneSuccess, k.Glyphs().Check+" layer 1 verified"),
			k.Paint(kit.ToneDanger, k.Glyphs().Cross+" build failed"),
			k.Paint(kit.ToneThinking, "thinking: the tests import the old path…"),
			k.Paint(kit.TonePrimary, "primary"),
		}, "\n"),
		k.StatusBar("WANDERSIM", k.Join(kit.ToneStrong, "22 models", "10 abliterated", "from $1"), "© 2026", inner),
	}
	page := lipgloss.NewStyle().
		Background(th.Color(theme.Background)).
		Foreground(th.Color(theme.Foreground)).
		Padding(1, 1).Width(width).
		Render(strings.Join(blocks, "\n\n"))
	fmt.Println(page)
	return nil
}
