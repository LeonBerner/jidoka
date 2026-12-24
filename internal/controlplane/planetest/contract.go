package planetest

import (
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// Methods are the methods of the public API. SignOut comes last, because it
// ends the session that calls it.
func Methods() []protoreflect.MethodDescriptor {
	var methods []protoreflect.MethodDescriptor
	protoregistry.GlobalFiles.RangeFilesByPackage("jidoka.v1", func(file protoreflect.FileDescriptor) bool {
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

func AccessOf(method protoreflect.MethodDescriptor) jidokav1.Access {
	return proto.GetExtension(optionsOf(method), jidokav1.E_Access).(jidokav1.Access)
}

func ForgePermissionOf(method protoreflect.MethodDescriptor) jidokav1.ForgePermission {
	return proto.GetExtension(optionsOf(method), jidokav1.E_ForgePermission).(jidokav1.ForgePermission)
}

func optionsOf(method protoreflect.MethodDescriptor) *descriptorpb.MethodOptions {
	options, _ := method.Options().(*descriptorpb.MethodOptions)
	return options
}
