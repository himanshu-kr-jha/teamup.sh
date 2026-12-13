package notifications

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// Backend hardening, section 2, criterion 3 (ticket 40): SendToUser takes the
// organization and reads only that organization's subscriptions.
//
// SendToUser(ctx, orgID, userID, payload) does not exist yet, so it is reached
// by reflection: the package keeps compiling, and the failure names the
// missing signature.
func TestSendToUserIgnoresAnotherOrganizationsSubscriptions(t *testing.T) {
	svc, pool, _ := tracedService(t)
	ctx := context.Background()
	orgA := testsupport.SeedOrg(t, pool)
	orgB := testsupport.SeedOrg(t, pool)

	phone := newPushEndpoint(t)
	if err := svc.SaveSubscription(ctx, orgB.OwnerID.String(), orgB.ID.String(),
		realSubscription(t, phone.server.URL+"/send/org-b")); err != nil {
		t.Fatalf("save subscription: %v", err)
	}

	method := reflect.ValueOf(svc).MethodByName("SendToUser")
	if method.Type().NumIn() != 4 {
		t.Fatalf("SendToUser takes %d arguments, want 4 (ctx, orgID, userID, payload): %s", method.Type().NumIn(), method.Type())
	}
	send := func(org uuid.UUID) {
		t.Helper()
		out := method.Call([]reflect.Value{
			reflect.ValueOf(ctx),
			idArg(t, org, method.Type().In(1)),
			idArg(t, orgB.OwnerID, method.Type().In(2)),
			reflect.ValueOf(PushPayload{Title: "hello", Body: "from the wrong org"}),
		})
		if err, _ := out[0].Interface().(error); err != nil {
			t.Fatalf("SendToUser: %v", err)
		}
	}

	send(orgA.ID)
	if requests, _ := phone.counts(); requests != 0 {
		t.Errorf("SendToUser under org A reached a device of somebody in org B (%d requests)", requests)
	}

	// The fake does count: the same call under the person's own org arrives.
	send(orgB.ID)
	if requests, _ := phone.counts(); requests != 1 {
		t.Errorf("SendToUser under the person's own org sent %d requests, want 1", requests)
	}
}

func idArg(t *testing.T, id uuid.UUID, want reflect.Type) reflect.Value {
	t.Helper()
	switch want {
	case reflect.TypeOf(uuid.UUID{}):
		return reflect.ValueOf(id)
	case reflect.TypeOf(""):
		return reflect.ValueOf(id.String())
	}
	t.Fatalf("an id parameter of type %s is neither a uuid.UUID nor a string", want)
	return reflect.Value{}
}
