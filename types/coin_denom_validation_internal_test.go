package types

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// defaultDenomRe is the regex ValidateDenom used before matchesDefaultDenom.
var defaultDenomRe = regexp.MustCompile(`^` + DefaultCoinDenomRegex() + `$`)

func TestMatchesDefaultDenom(t *testing.T) {
	cases := []struct {
		denom string
		valid bool
	}{
		{"", false},
		{"a", false},
		{"ab", false},
		{"abc", true},
		{"ATOM", true},
		{"atOm", true},
		{"x:y-z.1_2", true},
		{"ibc/7F1D3FCF4AE79E1554D670D1AD949A9BA4E4A3C76C63093E17E446A46061A7A2", true},
		{"factory/cosmos1ghekyjucln7y67ntx7cf27m9dpuxxemn4c8g4r/mytoken", true},
		{"a" + strings.Repeat("b", 127), true},
		{"a" + strings.Repeat("b", 128), false},
		{"1abc", false},
		{"/abc", false},
		{"-abc", false},
		{"ab c", false},
		{"abc ", false},
		{" abc", false},
		{"     ", false},
		{"abc\n", false},
		{"abc\x00", false},
		{"ab,c", false},
		{"ab+c", false},
		{"ab#c", false},
		{"éabc", false},
		{"abcé", false},
		{"abc\xff", false},
		{"abİc", false},
		{"abKc", false}, // Kelvin sign, folds to 'k' in case-insensitive matching
	}

	for _, tc := range cases {
		require.Equal(t, tc.valid, matchesDefaultDenom(tc.denom), "denom %q", tc.denom)
		require.Equal(t, defaultDenomRe.MatchString(tc.denom), matchesDefaultDenom(tc.denom), "denom %q disagrees with the regex", tc.denom)
	}
}

func TestValidateDenomFollowsCustomRegex(t *testing.T) {
	t.Cleanup(func() { SetCoinDenomRegex(DefaultCoinDenomRegex) })

	// "ab" is too short for the default regex
	SetCoinDenomRegex(func() string { return `[a-z]{2}` })
	require.False(t, isDefaultDenomRegex)
	require.NoError(t, ValidateDenom("ab"))
	require.Error(t, ValidateDenom("abc"))

	// a custom function returning the default regex is still the default regex
	SetCoinDenomRegex(func() string { return reDnmString })
	require.True(t, isDefaultDenomRegex)
	require.NoError(t, ValidateDenom("abc"))
	require.Error(t, ValidateDenom("ab"))

	SetCoinDenomRegex(DefaultCoinDenomRegex)
	require.True(t, isDefaultDenomRegex)
}

func FuzzMatchesDefaultDenom(f *testing.F) {
	for _, seed := range []string{"", "abc", "uatom", "ibc/27394FB092D2ECCD56123C74F36E4C1F926001CEADA9CA97EA622B25F41E5EB2", "a b", "éabc", "abc\n", "a" + strings.Repeat("b", 127)} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, denom string) {
		if got, want := matchesDefaultDenom(denom), defaultDenomRe.MatchString(denom); got != want {
			t.Fatalf("matchesDefaultDenom(%q) = %v, regex = %v", denom, got, want)
		}
	})
}
