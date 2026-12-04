package cdp

import (
	"encoding/json"
	"testing"
)

func TestIntegralNumbers(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"integer float", `42.0`, `42`},
		{"already integer", `42`, `42`},
		{"negative", `-3.00`, `-3`},
		{"zero", `0.0`, `0`},
		{"fraction", `1.5`, `1.5`},
		{"trailing nonzero", `2.01`, `2.01`},
		{"exponent", `1.0e5`, `1.0e5`},
		{"bare exponent", `1e+21`, `1e+21`},
		{"in a string", `"42.0"`, `"42.0"`},
		{"escaped quote", `"a\"1.0" `, `"a\"1.0" `},
		{"object", `{"x":640.0,"y":360.5,"k1.0":[1.0,true,null]}`, `{"x":640,"y":360.5,"k1.0":[1,true,null]}`},
		{"empty", ``, ``},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := string(integralNumbers(json.RawMessage(c.in))); got != c.want {
				t.Fatalf("integralNumbers(%s) = %s, want %s", c.in, got, c.want)
			}
		})
	}
}

func TestIntegralNumbersDecodeIntoInt(t *testing.T) {
	var v struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(integralNumbers(json.RawMessage(`{"total":7.0}`)), &v); err != nil || v.Total != 7 {
		t.Fatalf("decode = %+v, %v", v, err)
	}
}
