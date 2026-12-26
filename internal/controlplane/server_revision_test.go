package controlplane

import (
	"testing"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

func TestGetServerTellsItsRevisionApartFromTheOldestOneItAccepts(t *testing.T) {
	answer, err := serverAPI{side: revision.Side{Revision: 7, OldestAccepted: 3}}.GetServer(t.Context(), connect.NewRequest(&tsunev1.GetServerRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if answer.Msg.ApiRevision != 7 || answer.Msg.OldestClientRevision != 3 {
		t.Fatalf("GetServer = %v, want the revision 7 and the oldest client revision 3", answer.Msg)
	}
}
