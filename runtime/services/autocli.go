package services

import (
	"context"
	"strconv"
	"strings"

	gogogrpc "github.com/cosmos/gogoproto/grpc"
	"github.com/cosmos/gogoproto/proto"
	"github.com/iancoleman/strcase"
	"google.golang.org/grpc"
	protobuf "google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"
	cosmosmsg "cosmossdk.io/api/cosmos/msg/v1"
	"cosmossdk.io/core/appmodule"

	"github.com/cosmos/cosmos-sdk/types/module"
)

// AutoCLIQueryService implements the cosmos.autocli.v1.Query service.
type AutoCLIQueryService struct {
	autocliv1.UnimplementedQueryServer

	moduleOptions map[string]*autocliv1.ModuleOptions
}

// NewAutoCLIQueryService returns a AutoCLIQueryService for the provided modules.
func NewAutoCLIQueryService(appModules map[string]any) *AutoCLIQueryService {
	return &AutoCLIQueryService{
		moduleOptions: ExtractAutoCLIOptions(appModules),
	}
}

// ExtractAutoCLIOptions extracts autocli ModuleOptions from the provided app modules.
//
// Example Usage:
//
//	ExtractAutoCLIOptions(ModuleManager.Modules)
func ExtractAutoCLIOptions(appModules map[string]any) map[string]*autocliv1.ModuleOptions {
	moduleOptions := map[string]*autocliv1.ModuleOptions{}
	for modName, mod := range appModules {
		if autoCliMod, ok := mod.(interface {
			AutoCLIOptions() *autocliv1.ModuleOptions
		}); ok {
			moduleOptions[modName] = autoCliMod.AutoCLIOptions()
			continue
		}

		cfg := &autocliConfigurator{}

		// Discover the msg and query services registered for the module.
		if mod, ok := mod.(module.HasServices); ok {
			mod.RegisterServices(cfg)
		}

		if mod, ok := mod.(appmodule.HasServices); ok {
			err := mod.RegisterServices(cfg)
			if err != nil {
				panic(err)
			}
		}

		// check for errors in the configurator
		if cfg.Error() != nil {
			panic(cfg.Error())
		}

		tx := cfg.msgServer.commandDescriptor()
		query := cfg.queryServer.commandDescriptor()
		if tx != nil || query != nil {
			moduleOptions[modName] = &autocliv1.ModuleOptions{Tx: tx, Query: query}
		}
	}
	return moduleOptions
}

func (a AutoCLIQueryService) AppOptions(context.Context, *autocliv1.AppOptionsRequest) (*autocliv1.AppOptionsResponse, error) {
	return &autocliv1.AppOptionsResponse{
		ModuleOptions: a.moduleOptions,
	}, nil
}

// autocliConfigurator allows us to call RegisterServices and introspect the services
type autocliConfigurator struct {
	msgServer     autocliServiceRegistrar
	queryServer   autocliServiceRegistrar
	registryCache *protoregistry.Files
	err           error
}

var _ module.Configurator = &autocliConfigurator{}

func (a *autocliConfigurator) MsgServer() gogogrpc.Server { return &a.msgServer }

func (a *autocliConfigurator) QueryServer() gogogrpc.Server { return &a.queryServer }

func (a *autocliConfigurator) RegisterMigration(string, uint64, module.MigrationHandler) error {
	return nil
}

func (a *autocliConfigurator) RegisterService(sd *grpc.ServiceDesc, ss any) {
	if a.registryCache == nil {
		a.registryCache, a.err = proto.MergedRegistry()
	}

	desc, err := a.registryCache.FindDescriptorByName(protoreflect.FullName(sd.ServiceName))
	if err != nil {
		a.err = err
		return
	}

	if protobuf.HasExtension(desc.Options(), cosmosmsg.E_Service) {
		a.msgServer.RegisterService(sd, ss)
	} else {
		a.queryServer.RegisterService(sd, ss)
	}
}
func (a *autocliConfigurator) Error() error { return nil }

type autocliServiceRegistrar struct {
	services []*grpc.ServiceDesc
}

func (a *autocliServiceRegistrar) RegisterService(sd *grpc.ServiceDesc, _ any) {
	a.services = append(a.services, sd)
}

func (a *autocliServiceRegistrar) commandDescriptor() *autocliv1.ServiceCommandDescriptor {
	if len(a.services) == 0 {
		return nil
	}

	// Keep the last service at the module level for compatibility.
	last := len(a.services) - 1
	primary := a.services[last]
	desc := &autocliv1.ServiceCommandDescriptor{Service: primary.ServiceName}
	if last == 0 {
		return desc
	}

	used := map[string]struct{}{"help": {}}
	for _, method := range primary.Methods {
		used[commandNameKey(method.MethodName)] = struct{}{}
	}
	for _, stream := range primary.Streams {
		used[commandNameKey(stream.StreamName)] = struct{}{}
	}
	seen := map[string]struct{}{primary.ServiceName: {}}
	packageNameReplacer := strings.NewReplacer(".", "-", "_", "-")
	for _, service := range a.services[:last] {
		if _, exists := seen[service.ServiceName]; exists {
			continue
		}
		seen[service.ServiceName] = struct{}{}

		fullName := protoreflect.FullName(service.ServiceName)
		name := strings.Trim(strcase.ToKebab(string(fullName.Name())), "-")
		if name == "" {
			name = "service"
		}
		if _, exists := used[commandNameKey(name)]; exists {
			pkg := strings.ToLower(string(fullName.Parent()))
			base := strings.TrimLeft(packageNameReplacer.Replace(pkg)+"-"+name, "-")
			name = base
			for suffix := 2; ; suffix++ {
				if _, exists := used[commandNameKey(name)]; !exists {
					break
				}
				name = base + "-" + strconv.Itoa(suffix)
			}
		}
		used[commandNameKey(name)] = struct{}{}
		if desc.SubCommands == nil {
			desc.SubCommands = make(map[string]*autocliv1.ServiceCommandDescriptor)
		}
		desc.SubCommands[name] = &autocliv1.ServiceCommandDescriptor{Service: service.ServiceName}
	}
	return desc
}

func commandNameKey(name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(name), "-", ""), "_", "")
}

var _ autocliv1.QueryServer = &AutoCLIQueryService{}
