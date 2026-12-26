package controlplane

import (
	"context"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

type serverAPI struct{}

func (serverAPI) GetServer(context.Context, *connect.Request[tsunev1.GetServerRequest]) (*connect.Response[tsunev1.GetServerResponse], error) {
	server := revision.Server()
	return connect.NewResponse(&tsunev1.GetServerResponse{ApiRevision: server.Revision, OldestClientRevision: server.OldestAccepted}), nil
}
