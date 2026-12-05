package util

import (
	"runtime/debug"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "cosmossdk.io/api/cosmos/bank/v1beta1"
	_ "cosmossdk.io/client/v2/internal/testpbpulsar"
)

func TestIsSupportedVersion(t *testing.T) {
	mockBuildInfo := &debug.BuildInfo{
		Deps: []*debug.Module{
			{
				Path:    "github.com/cosmos/cosmos-sdk",
				Version: "v0.50.0",
			},
			{
				Path:    "cosmossdk.io/feegrant",
				Version: "v0.1.0",
			},
		},
	}

	cases := []struct {
		messageName string
		expected    bool
	}{
		{
			messageName: "testpbpulsar.Msg.Send",
			expected:    true,
		},
		{
			messageName: "testpbpulsar.Query.Echo",
			expected:    true,
		},
		{
			messageName: "testpbpulsar.Msg.Clawback",
			expected:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.messageName, func(t *testing.T) {
			desc, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(tc.messageName))
			if err != nil {
				t.Fatal(err)
			}

			methodDesc := desc.(protoreflect.MethodDescriptor)
			isSupported := isSupportedVersion(methodDesc, mockBuildInfo)
			if isSupported != tc.expected {
				t.Errorf("expected %v, got %v for %s", tc.expected, isSupported, methodDesc.FullName())
			}
		})
	}
}

func TestIsSupportedVersionComparesSemver(t *testing.T) {
	// DenomOwnersByQuery is annotated with "cosmos-sdk 0.50.3".
	desc, err := protoregistry.GlobalFiles.FindDescriptorByName("cosmos.bank.v1beta1.Query.DenomOwnersByQuery")
	if err != nil {
		t.Fatal(err)
	}
	methodDesc := desc.(protoreflect.MethodDescriptor)

	cases := []struct {
		sdkVersion string
		expected   bool
	}{
		{sdkVersion: "v0.50.2", expected: false},
		{sdkVersion: "v0.50.3", expected: true},
		{sdkVersion: "v0.50.10", expected: true},
		{sdkVersion: "v0.50.14", expected: true},
		{sdkVersion: "v0.53.0", expected: true},
		{sdkVersion: "v0.50.3-rc.1", expected: false},
	}

	for _, tc := range cases {
		t.Run(tc.sdkVersion, func(t *testing.T) {
			buildInfo := &debug.BuildInfo{
				Deps: []*debug.Module{{Path: "github.com/cosmos/cosmos-sdk", Version: tc.sdkVersion}},
			}
			if got := isSupportedVersion(methodDesc, buildInfo); got != tc.expected {
				t.Errorf("expected %v, got %v for cosmos-sdk %s", tc.expected, got, tc.sdkVersion)
			}
		})
	}
}

func TestParseVersion(t *testing.T) {
	cases := []struct {
		input              string
		expectedModuleName string
		expectedVersion    string
	}{
		{
			input:              "",
			expectedModuleName: "",
			expectedVersion:    "",
		},
		{
			input:              "Cosmos SDK 0.50",
			expectedModuleName: "cosmos-sdk",
			expectedVersion:    "v0.50",
		},
		{
			input:              "cosmos sdk 0.50",
			expectedModuleName: "cosmos-sdk",
			expectedVersion:    "v0.50",
		},
		{
			input:              "Cosmos-SDK 0.50",
			expectedModuleName: "cosmos-sdk",
			expectedVersion:    "v0.50",
		},
		{
			input:              "cosmos-sdk v0.50",
			expectedModuleName: "cosmos-sdk",
			expectedVersion:    "v0.50",
		},
		{
			input:              "cosmos-sdk v0.50.1",
			expectedModuleName: "cosmos-sdk",
			expectedVersion:    "v0.50.1",
		},
		{
			input:              "cosmos-sdk 0.47.0-veronica",
			expectedModuleName: "cosmos-sdk",
			expectedVersion:    "v0.47.0-veronica",
		},
		{
			input:              "x/feegrant v0.1.0",
			expectedModuleName: "feegrant",
			expectedVersion:    "v0.1.0",
		},
		{
			input:              "x/feegrant 0.1",
			expectedModuleName: "feegrant",
			expectedVersion:    "v0.1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			moduleName, version := parseVersion(tc.input)
			if moduleName != tc.expectedModuleName {
				t.Errorf("expected module name %s, got %s", tc.expectedModuleName, moduleName)
			}
			if version != tc.expectedVersion {
				t.Errorf("expected version %s, got %s", tc.expectedVersion, version)
			}
		})
	}
}
