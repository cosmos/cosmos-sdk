package types

import (
	"fmt"
)

// Default parameter values
const (
	DefaultMaxMemoCharacters      uint64 = 256
	DefaultTxSigLimit             uint64 = 7
	DefaultTxSizeCostPerByte      uint64 = 10
	DefaultSigVerifyCostED25519   uint64 = 590
	DefaultSigVerifyCostSecp256k1 uint64 = 1000

	// DefaultSigVerifyCostMlDsa65 is the gas cost of one ML-DSA-65 (FIPS 204)
	// signature verification. Derived from a verification benchmark relative to
	// the secp256k1 anchor (1000):
	//
	//	BenchmarkVerification/secp256k1   120147 ns/op
	//	BenchmarkVerification/ml_dsa_65    95544 ns/op   (~0.80x)
	//
	// The large ML-DSA signature is additionally charged via TxSizeCostPerByte.
	DefaultSigVerifyCostMlDsa65 uint64 = 750

	DefaultPubKeyRotationEnabled        = false
	DefaultPubKeyRotationCost    uint64 = 50000
)

// NewParams creates a new Params object with the default pubkey rotation params.
func NewParams(maxMemoCharacters, txSigLimit, txSizeCostPerByte, sigVerifyCostED25519, sigVerifyCostSecp256k1, sigVerifyCostMlDsa65 uint64) Params {
	return Params{
		MaxMemoCharacters:      maxMemoCharacters,
		TxSigLimit:             txSigLimit,
		TxSizeCostPerByte:      txSizeCostPerByte,
		SigVerifyCostED25519:   sigVerifyCostED25519,
		SigVerifyCostSecp256k1: sigVerifyCostSecp256k1,
		SigVerifyCostMlDsa65:   sigVerifyCostMlDsa65,
		PubKeyRotationEnabled:  DefaultPubKeyRotationEnabled,
		PubKeyRotationCost:     DefaultPubKeyRotationCost,
	}
}

// DefaultParams returns a default set of parameters.
func DefaultParams() Params {
	return Params{
		MaxMemoCharacters:      DefaultMaxMemoCharacters,
		TxSigLimit:             DefaultTxSigLimit,
		TxSizeCostPerByte:      DefaultTxSizeCostPerByte,
		SigVerifyCostED25519:   DefaultSigVerifyCostED25519,
		SigVerifyCostSecp256k1: DefaultSigVerifyCostSecp256k1,
		SigVerifyCostMlDsa65:   DefaultSigVerifyCostMlDsa65,
		PubKeyRotationEnabled:  DefaultPubKeyRotationEnabled,
		PubKeyRotationCost:     DefaultPubKeyRotationCost,
	}
}

// WithGenesisDefaults returns p with a zero PubKeyRotationCost set to its
// default, so genesis files exported before the param existed still load.
func (p Params) WithGenesisDefaults() Params {
	if p.PubKeyRotationCost == 0 {
		p.PubKeyRotationCost = DefaultPubKeyRotationCost
	}
	return p
}

// SigVerifyCostSecp256r1 returns gas fee of secp256r1 signature verification.
// Set by benchmarking current implementation:
//
//	BenchmarkSig/secp256k1     4334   277167 ns/op   4128 B/op   79 allocs/op
//	BenchmarkSig/secp256r1    10000   108769 ns/op   1672 B/op   33 allocs/op
//
// Based on the results above secp256k1 is 2.7x is slower. However we propose to discount it
// because we don't compare the cgo implementation of secp256k1, which is faster.
func (p Params) SigVerifyCostSecp256r1() uint64 {
	return p.SigVerifyCostSecp256k1 / 2
}

func validateTxSigLimit(i any) error {
	v, ok := i.(uint64)
	if !ok {
		return fmt.Errorf("invalid parameter type: %T", i)
	}

	if v == 0 {
		return fmt.Errorf("invalid tx signature limit: %d", v)
	}

	return nil
}

func validateSigVerifyCostMlDsa65(i any) error {
	v, ok := i.(uint64)
	if !ok {
		return fmt.Errorf("invalid parameter type: %T", i)
	}

	if v == 0 {
		return fmt.Errorf("invalid ML-DSA-65 signature verification cost: %d", v)
	}

	return nil
}

func validateSigVerifyCostED25519(i any) error {
	v, ok := i.(uint64)
	if !ok {
		return fmt.Errorf("invalid parameter type: %T", i)
	}

	if v == 0 {
		return fmt.Errorf("invalid ED25519 signature verification cost: %d", v)
	}

	return nil
}

func validateSigVerifyCostSecp256k1(i any) error {
	v, ok := i.(uint64)
	if !ok {
		return fmt.Errorf("invalid parameter type: %T", i)
	}

	if v == 0 {
		return fmt.Errorf("invalid SECP256k1 signature verification cost: %d", v)
	}

	return nil
}

func validatePubKeyRotationCost(i any) error {
	v, ok := i.(uint64)
	if !ok {
		return fmt.Errorf("invalid parameter type: %T", i)
	}

	if v == 0 {
		return fmt.Errorf("invalid pubkey rotation cost: %d", v)
	}

	return nil
}

func validateMaxMemoCharacters(i any) error {
	v, ok := i.(uint64)
	if !ok {
		return fmt.Errorf("invalid parameter type: %T", i)
	}

	if v == 0 {
		return fmt.Errorf("invalid max memo characters: %d", v)
	}

	return nil
}

func validateTxSizeCostPerByte(i any) error {
	v, ok := i.(uint64)
	if !ok {
		return fmt.Errorf("invalid parameter type: %T", i)
	}

	if v == 0 {
		return fmt.Errorf("invalid tx size cost per byte: %d", v)
	}

	return nil
}

// Validate checks that the parameters have valid values.
func (p Params) Validate() error {
	if err := validateTxSigLimit(p.TxSigLimit); err != nil {
		return err
	}
	if err := validateSigVerifyCostED25519(p.SigVerifyCostED25519); err != nil {
		return err
	}
	if err := validateSigVerifyCostSecp256k1(p.SigVerifyCostSecp256k1); err != nil {
		return err
	}
	if err := validateSigVerifyCostMlDsa65(p.SigVerifyCostMlDsa65); err != nil {
		return err
	}
	if err := validateMaxMemoCharacters(p.MaxMemoCharacters); err != nil {
		return err
	}
	if err := validateTxSizeCostPerByte(p.TxSizeCostPerByte); err != nil {
		return err
	}
	if err := validatePubKeyRotationCost(p.PubKeyRotationCost); err != nil {
		return err
	}

	return nil
}
