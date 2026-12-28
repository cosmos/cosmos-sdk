package services_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	bankv1beta1 "cosmossdk.io/api/cosmos/bank/v1beta1"
	distributionv1beta1 "cosmossdk.io/api/cosmos/distribution/v1beta1"
	stakingv1beta1 "cosmossdk.io/api/cosmos/staking/v1beta1"

	"github.com/cosmos/cosmos-sdk/runtime/services"
	"github.com/cosmos/cosmos-sdk/types/module"
)

type serviceModule func(module.Configurator)

func (m serviceModule) RegisterServices(cfg module.Configurator) { m(cfg) }

type grpcServiceModule struct{}

func (grpcServiceModule) IsAppModule()        {}
func (grpcServiceModule) IsOnePerModuleType() {}

func (grpcServiceModule) RegisterServices(registrar grpc.ServiceRegistrar) error {
	registrar.RegisterService(&bankv1beta1.Msg_ServiceDesc, nil)
	registrar.RegisterService(&bankv1beta1.Query_ServiceDesc, nil)
	registrar.RegisterService(&stakingv1beta1.Msg_ServiceDesc, nil)
	registrar.RegisterService(&stakingv1beta1.Query_ServiceDesc, nil)
	return nil
}

func TestExtractAutoCLIOptions(t *testing.T) {
	options := services.ExtractAutoCLIOptions(map[string]any{
		"multi": serviceModule(func(cfg module.Configurator) {
			cfg.MsgServer().RegisterService(&bankv1beta1.Msg_ServiceDesc, nil)
			cfg.MsgServer().RegisterService(&stakingv1beta1.Msg_ServiceDesc, nil)
			cfg.QueryServer().RegisterService(&bankv1beta1.Query_ServiceDesc, nil)
			cfg.QueryServer().RegisterService(&stakingv1beta1.Query_ServiceDesc, nil)
		}),
		"single": serviceModule(func(cfg module.Configurator) {
			cfg.QueryServer().RegisterService(&bankv1beta1.Query_ServiceDesc, nil)
		}),
		"empty": serviceModule(func(module.Configurator) {}),
		"grpc":  grpcServiceModule{},
	})

	multi := options["multi"]
	require.Equal(t, stakingv1beta1.Msg_ServiceDesc.ServiceName, multi.GetTx().GetService())
	require.Equal(t, stakingv1beta1.Query_ServiceDesc.ServiceName, multi.GetQuery().GetService())
	require.Len(t, multi.GetTx().GetSubCommands(), 1)
	require.Len(t, multi.GetQuery().GetSubCommands(), 1)
	bankMsg := bankv1beta1.Msg_ServiceDesc.ServiceName
	bankQuery := bankv1beta1.Query_ServiceDesc.ServiceName
	require.Equal(t, bankMsg, multi.GetTx().GetSubCommands()["msg"].GetService())
	require.Equal(t, bankQuery, multi.GetQuery().GetSubCommands()["query"].GetService())
	require.Equal(t, multi, options["grpc"])

	single := options["single"]
	require.Nil(t, single.GetTx())
	require.Equal(t, bankQuery, single.GetQuery().GetService())
	require.Empty(t, single.GetQuery().GetSubCommands())
	require.NotContains(t, options, "empty")
}

func TestExtractAutoCLIOptionsCommandNameCollisions(t *testing.T) {
	options := services.ExtractAutoCLIOptions(map[string]any{
		"same-short-name": serviceModule(func(cfg module.Configurator) {
			cfg.QueryServer().RegisterService(&bankv1beta1.Query_ServiceDesc, nil)
			cfg.QueryServer().RegisterService(&distributionv1beta1.Query_ServiceDesc, nil)
			cfg.QueryServer().RegisterService(&stakingv1beta1.Query_ServiceDesc, nil)
		}),
		"existing-method": serviceModule(func(cfg module.Configurator) {
			cfg.QueryServer().RegisterService(&grpc.ServiceDesc{ServiceName: "example.v1.Balance"}, nil)
			cfg.QueryServer().RegisterService(&bankv1beta1.Query_ServiceDesc, nil)
		}),
		"same-qualified-name-after-normalization": serviceModule(func(cfg module.Configurator) {
			cfg.QueryServer().RegisterService(&grpc.ServiceDesc{ServiceName: "example.v1.Query"}, nil)
			cfg.QueryServer().RegisterService(&grpc.ServiceDesc{ServiceName: "foo.bar_baz.Query"}, nil)
			cfg.QueryServer().RegisterService(&grpc.ServiceDesc{ServiceName: "foo_bar.baz.Query"}, nil)
			cfg.QueryServer().RegisterService(&bankv1beta1.Query_ServiceDesc, nil)
		}),
	})

	colliding := options["same-short-name"].GetQuery().GetSubCommands()
	require.Len(t, colliding, 2)
	require.Equal(t, bankv1beta1.Query_ServiceDesc.ServiceName, colliding["query"].GetService())
	require.Equal(t, distributionv1beta1.Query_ServiceDesc.ServiceName, colliding["cosmos-distribution-v1beta1-query"].GetService())

	query := options["existing-method"].GetQuery()
	require.Equal(t, bankv1beta1.Query_ServiceDesc.ServiceName, query.GetService())
	require.NotContains(t, query.GetSubCommands(), "balance")
	require.Equal(t, "example.v1.Balance", query.GetSubCommands()["example-v1-balance"].GetService())

	qualified := options["same-qualified-name-after-normalization"].GetQuery().GetSubCommands()
	require.Len(t, qualified, 3)
	require.Equal(t, "foo.bar_baz.Query", qualified["foo-bar-baz-query"].GetService())
	require.Equal(t, "foo_bar.baz.Query", qualified["foo-bar-baz-query-2"].GetService())
}
