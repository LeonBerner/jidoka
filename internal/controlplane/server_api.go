package controlplane

import (
	"context"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

type serverAPI struct{ side revision.Side }

func (a serverAPI) GetServer(context.Context, *connect.Request[tsunev1.GetServerRequest]) (*connect.Response[tsunev1.GetServerResponse], error) {
	return connect.NewResponse(&tsunev1.GetServerResponse{ApiRevision: a.side.Revision, OldestClientRevision: a.side.OldestAccepted}), nil
}
