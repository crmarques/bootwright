package main

import "github.com/crmarques/bootwright/internal/cli"

// secretCustody is the custody service the command journal wraps.
func secretCustody(services cli.Services) cli.SecretService {
	if journaled, ok := services.Secrets.(journaledSecrets); ok {
		return journaled.SecretService
	}
	return services.Secrets
}
