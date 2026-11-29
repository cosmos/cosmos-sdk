package baseapp

import (
	"testing"

	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"
)

func TestSanitizeQueryMetricKey(t *testing.T) {
	testCases := []struct {
		name string
		path string
		exp  string
	}{
		{"empty", "", ""},
		{"already safe", "query_count", "query_count"},
		{"colon preserved", "store:acc", "store:acc"},
		{"store path", "/store/acc/key", "_store_acc_key"},
		{"grpc path", "/cosmos.bank.v1beta1.Query/Balance", "_cosmos_bank_v1beta1_Query_Balance"},
		{"angle brackets", "/cosmos/slashing/v1beta1/signing_infos/<addr>", "_cosmos_slashing_v1beta1_signing_infos__addr_"},
		{"assorted invalid chars", "a b=c.d-e/f<g>h{i}\"j\n", "a_b_c_d_e_f_g_h_i__j_"},
		{"non-ascii", "/store/ключ", "_store_____"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeQueryMetricKey(tc.path)
			require.Equal(t, tc.exp, got)
			if got != "" {
				require.True(t, model.LegacyValidation.IsValidMetricName(got), "invalid metric name %q", got)
			}
		})
	}
}
