package math_test

import (
	"math/big"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"cosmossdk.io/math"
)

func TestPaddedIntegerLiterals(t *testing.T) {
	t.Parallel()
	zeros := strings.Repeat("0", 320)
	for _, text := range []string{
		zeros, "+" + zeros + "7", "-0x" + zeros + "aF",
		"0B_" + zeros + "1_0", "0o_" + zeros + "7",
		"0" + strings.Repeat("_0", 160) + "_5",
	} {
		var want big.Int
		require.NoError(t, want.UnmarshalText([]byte(text)))
		var i math.Int
		require.NoError(t, i.Unmarshal([]byte(text)))
		require.Equal(t, want.String(), i.String())
		parsed, ok := math.NewIntFromString(text)
		require.True(t, ok)
		require.True(t, parsed.Equal(i))
		var d math.LegacyDec
		require.NoError(t, d.Unmarshal([]byte(text)))
		require.Equal(t, want.String(), d.BigInt().String())
		if want.Sign() >= 0 {
			var u math.Uint
			require.NoError(t, u.Unmarshal([]byte(text)))
			require.Equal(t, want.String(), u.String())
			parsed, err := math.ParseUint(text)
			require.NoError(t, err)
			require.True(t, parsed.Equal(u))
		}
	}
	// Decimal strings are parsed in base 10 even with leading zeros.
	d, err := math.LegacyNewDecFromStr(zeros + "8.9")
	require.NoError(t, err)
	require.True(t, d.Equal(math.LegacyMustNewDecFromStr("8.9")))
}

func TestLongLiteralErrors(t *testing.T) {
	t.Parallel()
	digits := strings.Repeat("1", 320)
	var i math.Int
	var u math.Uint
	var d math.LegacyDec
	for _, text := range []string{
		digits + "_", digits + "__1", digits + "g",
		"0b" + digits + "2", "0O" + digits + "8", "0" + digits + "9",
		"+_" + digits, "0x__" + digits,
	} {
		data := []byte(text)
		want := new(big.Int).UnmarshalText(data)
		require.Error(t, want)
		require.EqualError(t, i.Unmarshal(data), want.Error())
		require.EqualError(t, u.Unmarshal(data), want.Error())
		require.EqualError(t, d.Unmarshal(data), want.Error())
	}
	require.ErrorContains(t, i.Unmarshal([]byte(digits)), "integer out of range")
	require.ErrorContains(t, u.Unmarshal([]byte(digits)), "integer out of range")
	require.EqualError(t, u.Unmarshal([]byte("-"+digits)), "non-positive integer")
	require.EqualError(t, d.Unmarshal([]byte(digits)), "decimal out of range")
	_, ok := math.NewIntFromString(digits)
	require.False(t, ok)
	_, err := math.ParseUint(digits)
	require.ErrorContains(t, err, "integer out of range")
	_, err = math.LegacyNewDecFromStr(digits)
	require.ErrorIs(t, err, math.ErrLegacyInvalidDecimalStr)
	_, err = math.LegacyNewDecFromStr(digits + "_1")
	require.ErrorContains(t, err, "failed to set decimal string")
}

func TestBinaryDecimalLimit(t *testing.T) {
	t.Parallel()
	limit := new(big.Int).Lsh(big.NewInt(1), math.MaxBitLen)
	limit.Mul(limit, big.NewInt(1_000_000_000_000_000_000))
	var d math.LegacyDec
	require.Error(t, d.Unmarshal([]byte("0b"+limit.Text(2))))
	limit.Sub(limit, big.NewInt(1))
	require.NoError(t, d.Unmarshal([]byte("0b"+limit.Text(2))))
	require.Equal(t, limit.String(), d.BigInt().String())
}
