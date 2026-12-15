// Package secretsmanager reads and writes a secret's current value. It is for tools that set a secret's value, such as
// a setup CLI; a service that only reads its config from secrets uses cfg.NewAWSSecretsManagerOption.
package secretsmanager

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	gaws "github.com/project-init/gommon/pkg/aws"
)

const defaultTimeout = 5 * time.Second

// Client reads and writes secrets' values. Build one with New and reuse it.
type Client struct {
	api *secretsmanager.Client
}

// New builds a client from gommon's AWS config.
func New() *Client {
	return &Client{api: secretsmanager.NewFromConfig(gaws.GetConfig())}
}

// Value returns the current string value of the secret id names, by name or ARN. A secret that has no value yet is an
// error, as is a binary one. The value is never part of an error. Each call waits at most 5 seconds.
func (c *Client) Value(ctx context.Context, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	out, err := c.api.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(id)})
	if err != nil {
		return "", fmt.Errorf("reading secret %s: %w", id, err)
	}
	if out.SecretString == nil {
		return "", fmt.Errorf("secret %s holds a binary value, not a string", id)
	}
	return *out.SecretString, nil
}

// PutValue makes value the current string value of the secret id names, by name or ARN. The secret must exist; the
// previous value stays as its AWSPREVIOUS version. The value is never part of an error. Each call waits at most
// 5 seconds.
func (c *Client) PutValue(ctx context.Context, id, value string) error {
	ctx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	_, err := c.api.PutSecretValue(ctx, &secretsmanager.PutSecretValueInput{
		SecretId:     aws.String(id),
		SecretString: aws.String(value),
	})
	if err != nil {
		return fmt.Errorf("writing secret %s: %w", id, err)
	}
	return nil
}
