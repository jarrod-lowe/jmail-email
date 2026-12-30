// Package receive gives each email that ses-mail received to core.
package receive

import (
	"context"
	"fmt"
	"os"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/jarrod-lowe/jmail-core/typekit"
)

// kind is what core calls this type of message, and its addresses.
const kind = "email"

// Handler is the code behind the receive function.
type Handler struct {
	core        *typekit.Client
	sqs         sender
	unroutedURL string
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
	return &Handler{core: core, sqs: sqs.NewFromConfig(cfg), unroutedURL: os.Getenv("UNROUTED_QUEUE_URL")}, nil
}
