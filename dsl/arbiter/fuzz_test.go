package arbiter_test

import (
	"testing"

	"github.com/odvcencio/kuda/dsl/arbiter"
)

func FuzzParseAndLowerArbiter(f *testing.F) {
	seeds := []string{
		flagshipFraudArb,
		cleanDisjointArb,
		contradictoryArb,
		cyclicExpertArb,
		`rule Simple priority 1 {
    when { tx.amount > $50.00 and tx.country in ["US", "CA"] }
    then allow { fast: true }
    otherwise deny { reason: "geo" }
}`,
		`strategy Route returns Out {
    rollout 25 by subject.id when { req.tier == "vip" } then allow { q: "fast" }
    else review { q: "std" }
}`,
		`flag Beta type boolean default "false" {
    when { user.plan == "pro" } then "true"
    else when { true } then "false"
}`,
		`expert rule R1 priority 1 {
    no_loop
    when { any a in facts.Item { a.score > 10 } }
    then assert Tagged { key: "k" }
}`,
		``,
		`# comment only`,
		`policy { rule { when { (((`,
		`rule R { when { a.b == $9999999999999999999999999999999 } then deny {} }`,
		`rule R { when { a.b > 99999999999999999999d and c in [ } then }`,
		`expert rule E { when { any x in facts.F { x.v != "unterminated`,
		`arbiter A { stream s source x on * chain y }`,
		"\x00\xff\"'$1.2.3&|!@#$%^*()",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			return
		}
		pol, diags, err := arbiter.Parse("fuzz.arb", data)
		if err == nil && len(diags) == 0 && pol != nil {
			_, _, _ = arbiter.Lower(pol)
		}
	})
}
