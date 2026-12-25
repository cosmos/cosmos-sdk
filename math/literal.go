package math

import (
	"errors"
	"fmt"
	"math/big"
)

// Even in binary, the largest supported value (a scaled LegacyDec) needs
// at most MaxBitLen + 60 digits, since 10^18 < 2^60. Use the same conservative
// cutoff in every base and leave exact range checks to the caller.
const maxLiteralDigits = MaxBitLen + 60

var (
	errLiteralTooWide = fmt.Errorf("integer out of range; max: %d", MaxBitLen)
	errInvalidLiteral = errors.New("invalid integer literal")
)

// checkLiteral bounds the significant digits passed to math/big. Short inputs
// go directly to the normal parser. For longer inputs, check the entire syntax
// before returning a range error. Base 0 allows prefixes and separators, while
// base 10 (the combined digits of a LegacyDec) treats leading zeros as padding.
func checkLiteral[T string | []byte](text T, base int) error {
	if len(text) <= maxLiteralDigits {
		return nil
	}
	digits := text
	if digits[0] == '+' || digits[0] == '-' {
		digits = digits[1:]
	}
	auto := base == 0
	// An underscore may immediately follow a base prefix or a digit.
	allowSep := false
	if auto {
		base = 10
		if digits[0] == '0' {
			base = 8
			allowSep = true
			digits = digits[1:]
			switch digits[0] {
			case 'b', 'B':
				base = 2
				digits = digits[1:]
			case 'o', 'O':
				digits = digits[1:]
			case 'x', 'X':
				base = 16
				digits = digits[1:]
			}
		}
	}

	significant := 0
	for i := 0; i < len(digits); i++ {
		c := digits[i]
		switch {
		case c == '_' && allowSep:
			allowSep = false
			continue
		case c >= '0' && c <= '9' && int(c-'0') < base:
		case base == 16 && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'):
		default:
			return errInvalidLiteral
		}
		allowSep = auto
		if significant != 0 || c != '0' {
			significant++
		}
	}
	if auto && !allowSep {
		return errInvalidLiteral
	}
	if significant > maxLiteralDigits {
		return errLiteralTooWide
	}
	return nil
}

func parseInteger(text string, base int) (*big.Int, error) {
	if err := checkLiteral(text, base); err != nil {
		return nil, err
	}
	n, ok := new(big.Int).SetString(text, base)
	if !ok {
		return nil, errInvalidLiteral
	}
	return n, nil
}

func unmarshalInteger(i *big.Int, data []byte) error {
	if err := checkLiteral(data, 0); err != nil {
		if errors.Is(err, errInvalidLiteral) {
			return fmt.Errorf("math/big: cannot unmarshal %q into a *big.Int", data)
		}
		return err
	}
	return i.UnmarshalText(data)
}
