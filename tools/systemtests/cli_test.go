package systemtests

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseResultCodeWithGasEstimate(t *testing.T) {
	out := "gas estimate: 150235\n{\"height\":\"0\",\"txhash\":\"AB\",\"code\":0,\"raw_log\":\"\"}"
	code, _ := parseResultCode(t, out)
	require.Equal(t, int64(0), code)

	out = "gas estimate: 1\n{\"code\":5,\"raw_log\":\"insufficient funds\"}"
	code, details := parseResultCode(t, out)
	require.Equal(t, int64(5), code)
	require.Equal(t, "insufficient funds", details)
}

func TestTxResponseJSON(t *testing.T) {
	specs := map[string]struct {
		in  string
		exp string
	}{
		"json only":    {in: `{"code":0}`, exp: `{"code":0}`},
		"gas estimate": {in: "gas estimate: 1\n{\"code\":0}", exp: `{"code":0}`},
		"no json":      {in: "broadcast error", exp: "broadcast error"},
		"empty":        {in: "", exp: ""},
	}
	for name, spec := range specs {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, spec.exp, txResponseJSON(spec.in))
		})
	}
}
