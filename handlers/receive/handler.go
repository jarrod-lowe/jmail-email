// Package receive gives each email that ses-mail received to core.
package receive

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/jarrod-lowe/jmail-core/contract"
	"github.com/jarrod-lowe/jmail-core/typekit"

	"github.com/jarrod-lowe/jmail-email/internal/message"
	"github.com/jarrod-lowe/jmail-email/internal/rawemail"
)

// kind is what core calls this type of message, and its addresses.
const kind = message.Kind

// registerLimit is less than the 10 seconds that AWS gives a function to start.
const registerLimit = 5 * time.Second

// manifest is what core is told about emails. Core's TYPE-CONTRACT.md explains it.
//
//go:embed manifest.json
var manifest []byte

// Handler is the code behind the receive function.
type Handler struct {
	core        *typekit.Client
	emails      emails
	sqs         sender
	unroutedURL string
}

// emails is where the raw emails are.
type emails interface {
	Get(ctx context.Context, sesMessageID string) ([]byte, error)
}

// sender is the part of SQS that receive uses.
type sender interface {
	SendMessage(context.Context, *sqs.SendMessageInput, ...func(*sqs.Options)) (*sqs.SendMessageOutput, error)
}

// New runs once per cold start.
func New(ctx context.Context) (*Handler, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the AWS configuration: %w", err)
	}
	core, err := typekit.New(os.Getenv("CORE_URL"), kind, cfg)
	if err != nil {
		return nil, err
	}
	raw, err := rawemail.New(os.Getenv("RAW_EMAIL_URL"), cfg)
	if err != nil {
		return nil, err
	}
	if err := register(ctx, core); err != nil {
		return nil, err
	}
	return &Handler{core: core, emails: raw, sqs: sqs.NewFromConfig(cfg), unroutedURL: os.Getenv("UNROUTED_QUEUE_URL")}, nil
}

// register tells core about emails. If core doesn't take that, the last good manifest stays in use, so it is only logged.
// If there has never been one, core refuses each email, typekit registers again, and in the end the email is set aside
// with an alarm.
func register(ctx context.Context, core *typekit.Client) error {
	m, err := contract.ParseManifest(manifest)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, registerLimit)
	defer cancel()
	if err := core.Register(ctx, m); err != nil {
		slog.ErrorContext(ctx, "core didn't take the manifest", "error", err.Error())
	}
	return nil
}
