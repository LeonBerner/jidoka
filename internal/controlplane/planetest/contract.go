package planetest

import (
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

// Methods are the methods of the public API. SignOut comes last, because it
// ends the session that calls it.
func Methods() []protoreflect.MethodDescriptor {
	var methods []protoreflect.MethodDescriptor
	protoregistry.GlobalFiles.RangeFilesByPackage("tsune.v1", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				methods = append(methods, service.Methods().Get(j))
			}
		}
		return true
	})
	last := func(m protoreflect.MethodDescriptor) string {
		if m.Name() == "SignOut" {
			return "~"
		}
		return string(m.FullName())
	}
	slices.SortFunc(methods, func(a, b protoreflect.MethodDescriptor) int { return strings.Compare(last(a), last(b)) })
	return methods
}

func PathOf(method protoreflect.MethodDescriptor) string {
	return "/api/" + string(method.Parent().FullName()) + "/" + string(method.Name())
}

func AccessOf(method protoreflect.MethodDescriptor) tsunev1.Access {
	return proto.GetExtension(optionsOf(method), tsunev1.E_Access).(tsunev1.Access)
}

func ForgePermissionOf(method protoreflect.MethodDescriptor) tsunev1.ForgePermission {
	return proto.GetExtension(optionsOf(method), tsunev1.E_ForgePermission).(tsunev1.ForgePermission)
}

func optionsOf(method protoreflect.MethodDescriptor) *descriptorpb.MethodOptions {
	options, _ := method.Options().(*descriptorpb.MethodOptions)
	return options
}
