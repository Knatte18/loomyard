// gopanic_test.go pins where a goroutine's panic goes: the catcher its context carries, or a group's waiter.

package gopanic_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gopanic"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGroup_WaitRaisesAGoroutinesPanicOnItsCaller(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var group gopanic.Group
	group.Go(func() { panic("boom") })
	raised := func() (recovered any) {
		defer func() { recovered = recover() }()
		group.Wait()
		return nil
	}()
	if text, _ := raised.(string); !strings.HasPrefix(text, "boom\n") {
		t.Errorf("Wait panicked with %v; want the goroutine's panic value and stack", raised)
	}
	group.Wait()
}

func TestGo_HandsAPanicToTheContextsCatcher(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type caught struct {
		recovered any
		stack     string
	}
	catches := make(chan caught, 1)
	ctx := gopanic.WithCatcher(context.Background(), func(recovered any, stack []byte) {
		catches <- caught{recovered, string(stack)}
	})
	gopanic.Go(ctx, func() { panic("boom") })
	got := <-catches
	if got.recovered != "boom" {
		t.Errorf("recovered = %v; want boom", got.recovered)
	}
	if !strings.Contains(got.stack, "gopanic_test.TestGo_HandsAPanicToTheContextsCatcher") {
		t.Errorf("stack = %q; want the panicking goroutine's frames", got.stack)
	}
}
