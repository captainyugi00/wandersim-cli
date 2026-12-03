package domain

import (
	"fmt"
	"math"
)

// Micros is an amount of US dollars in millionths. Prices such as $0.015
// per million tokens stay exact; no floats in accounting.
type Micros int64

const (
	microsPerDollar = 1_000_000
	centsPerDollar  = 100
	microsPerCent   = microsPerDollar / centsPerDollar
)

// Dollars returns the amount as float64 dollars, for display only.
func (m Micros) Dollars() float64 { return float64(m) / microsPerDollar }

// String renders dollars with as many decimals as the value needs, at
// least two: $1.60, $0.015, $0.075.
func (m Micros) String() string {
	if m%microsPerCent == 0 {
		return fmt.Sprintf("$%.2f", m.Dollars())
	}
	return "$" + trimZeros(fmt.Sprintf("%.6f", m.Dollars()))
}

func trimZeros(s string) string {
	for len(s) > 0 && s[len(s)-1] == '0' {
		s = s[:len(s)-1]
	}
	return s
}

// tokensPerMillion is the unit wandersim prices are quoted in.
const tokensPerMillion = 1_000_000

// CostOf returns the price of n tokens at a per-million rate, rounded up
// to the next micro-dollar.
func CostOf(n int64, perMillion Micros) Micros {
	return Micros(math.Ceil(float64(n) * float64(perMillion) / tokensPerMillion))
}
