package controlplane

import (
	"os"
	"regexp"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

var docExample = regexp.MustCompile("(?s)<!-- (tsune\\.v1\\.\\w+)/(\\w+) (request|response) -->\\n```json\\n(.*?)\\n```")

func TestRunAPIDocExamples(t *testing.T) {
	page, err := os.ReadFile("../../docs/run-api.md")
	if err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for _, match := range docExample.FindAllStringSubmatch(string(page), -1) {
		service, method, direction, body := match[1], match[2], match[3], match[4]
		descriptor, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(service + "." + method))
		if err != nil {
			t.Errorf("%s/%s %s: no such method in the contract: %v", service, method, direction, err)
			continue
		}
		methodDescriptor, ok := descriptor.(protoreflect.MethodDescriptor)
		if !ok {
			t.Errorf("%s/%s %s: not a method", service, method, direction)
			continue
		}
		message := methodDescriptor.Input()
		if direction == "response" {
			message = methodDescriptor.Output()
		}
		kind, err := protoregistry.GlobalTypes.FindMessageByName(message.FullName())
		if err != nil {
			t.Errorf("%s/%s %s: %v", service, method, direction, err)
			continue
		}
		if err := (protojson.UnmarshalOptions{DiscardUnknown: false}).Unmarshal([]byte(body), kind.New().Interface()); err != nil {
			t.Errorf("%s/%s %s example is not a %s: %v", service, method, direction, message.Name(), err)
			continue
		}
		documented[service+"/"+method+" "+direction] = true
	}
	for _, file := range []protoreflect.FileDescriptor{tsunev1.File_tsune_v1_jobs_proto, tsunev1.File_tsune_v1_runs_proto} {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				for _, direction := range []string{"request", "response"} {
					if key := string(service.FullName()) + "/" + string(method.Name()) + " " + direction; !documented[key] {
						t.Errorf("docs/run-api.md has no %s example for %s/%s; add a json block after <!-- %s/%s %s -->", direction, service.FullName(), method.Name(), service.FullName(), method.Name(), direction)
					}
				}
			}
		}
	}
}
