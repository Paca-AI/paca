package executor

import "testing"

func TestResolveProviderEnv_BedrockMapsToGoosesAwsBedrockProvider(t *testing.T) {
	provider, envVar := resolveProviderEnv("bedrock")
	if provider != "aws_bedrock" || envVar != "AWS_BEARER_TOKEN_BEDROCK" {
		t.Errorf("got (%q, %q), want (aws_bedrock, AWS_BEARER_TOKEN_BEDROCK)", provider, envVar)
	}
}

func TestBuildAgentContainerEnv_BedrockInjectsBearerToken(t *testing.T) {
	env := buildEnvForTest(t, "bedrock", "")
	if env["GOOSE_PROVIDER"] != "aws_bedrock" {
		t.Errorf("GOOSE_PROVIDER = %q, want aws_bedrock", env["GOOSE_PROVIDER"])
	}
	if env["AWS_BEARER_TOKEN_BEDROCK"] != "sk-test" {
		t.Errorf("AWS_BEARER_TOKEN_BEDROCK = %q, want the agent's API key", env["AWS_BEARER_TOKEN_BEDROCK"])
	}
}
