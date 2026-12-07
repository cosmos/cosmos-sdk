package review

import (
	"encoding/json"
	"strings"
	"testing"
)

const fixture = `{"body":{"messages":[{"@type":"/cosmos.bank.v1beta1.MsgSend","to_address":"cosmos1recipient","amount":[{"denom":"uatom","amount":"9007199254740993"}]},{"@type":"/custom.Unknown","value":"opaque"}],"memo":"review","timeout_height":"10"},"auth_info":{"fee":{"amount":[{"denom":"uatom","amount":"2"}],"gas_limit":"200000","granter":"cosmos1granter"}},"signatures":[]}`

func TestBuildAndVerify(t *testing.T) {
	ctx := Context{"chain-1", 9007199254740993, 4, "SIGN_MODE_DIRECT"}
	input := []byte(fixture)
	record, err := Build(input, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(record.MessageTypes) != 2 || record.MessageTypes[1] != "/custom.Unknown" {
		t.Fatal(record.MessageTypes)
	}
	if err := Verify(record.ReviewDigest, input, ctx); err != nil {
		t.Fatal(err)
	}
	input[0] = ' '
	if string(record.UnsignedJSON) != fixture {
		t.Fatal("record aliases caller input")
	}
	encoded, err := json.Marshal(record)
	if err != nil || !strings.Contains(string(encoded), `"account_number":"9007199254740993"`) {
		t.Fatal(string(encoded), err)
	}
	for _, changed := range []string{strings.Replace(fixture, "cosmos1recipient", "cosmos1other", 1), strings.Replace(fixture, `"amount":"2"`, `"amount":"3"`, 1), fixture + " "} {
		if Verify(record.ReviewDigest, []byte(changed), ctx) == nil {
			t.Fatal("accepted changed bytes")
		}
	}
	for _, changed := range []Context{{"other", ctx.AccountNumber, 4, ctx.SignMode}, {ctx.ChainID, 1, 4, ctx.SignMode}, {ctx.ChainID, ctx.AccountNumber, 5, ctx.SignMode}, {ctx.ChainID, ctx.AccountNumber, 4, "other"}} {
		if Verify(record.ReviewDigest, []byte(fixture), changed) == nil {
			t.Fatal("accepted changed context")
		}
	}
}

func TestInvalidTransactions(t *testing.T) {
	ctx := Context{"chain-1", 1, 1, "SIGN_MODE_DIRECT"}
	for _, input := range []string{"{", `{}`, strings.Replace(fixture, `"signatures":[]`, `"signatures":["abc"]`, 1), strings.Replace(fixture, `"@type":"/custom.Unknown"`, `"other":"unknown"`, 1)} {
		if _, err := Build([]byte(input), ctx); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
	if _, err := Build([]byte(fixture), Context{}); err == nil {
		t.Fatal("accepted empty context")
	}
}
