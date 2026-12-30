// These are the tests of resolveAddresses, a call of the API core. The pipeline runs them against each environment
// after it has deployed it. To run them yourself:
//
//	rdk-managed/pipeline/deploy-tests.sh <environment>
package smoke_test

import (
	"net/http"
	"testing"

	"github.com/jarrod-lowe/jmail-email/rdk-managed/deploy-tests/smoke"
)

// lookup asks who owns an address that is nobody's. It only reads, so it can run anywhere.
func lookup(kind string) smoke.CoreResolveAddressesRequest {
	return smoke.CoreResolveAddressesRequest{Type: kind, Body: map[string]any{
		"addresses": []map[string]string{{"kind": "email", "value": "nobody@madeup.example"}},
	}}
}

// The answer is that nobody owns it, which isn't an error.
func TestCoreResolveAddressesAnswers(t *testing.T) {
	reply := smoke.Core(t).ResolveAddresses(lookup("email"))
	reply.Answered()
	if reply.Status != http.StatusOK {
		t.Fatalf("the status is %d, not 200", reply.Status)
	}
	if string(reply.Body) != "{}" {
		t.Error("the body is not exactly {}")
	}
}

// AWS refuses a request that is not signed, and the function never gets it.
func TestCoreResolveAddressesRefusesUnsigned(t *testing.T) {
	smoke.Core(t).Unsigned().ResolveAddresses(lookup("email")).Refused()
}

// This project may call core only as the type email, so AWS refuses the same request as any other type.
func TestCoreResolveAddressesRefusesAnotherType(t *testing.T) {
	smoke.Core(t).WithoutRetry().ResolveAddresses(lookup("madeup")).Refused()
}
