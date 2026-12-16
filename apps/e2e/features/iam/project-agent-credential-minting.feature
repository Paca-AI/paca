@iam @security
Feature: Minting a project agent's credential is bounded by project role assignment
  A key or bridge token lets its holder act with the agent's roles inside the
  project. agents:write alone must not let a project Editor borrow the
  authority of an agent holding project Admin (GHSA-ff88-f94w-7fqc).

  Scenario Outline: A project Editor cannot mint a credential for a project Admin agent
    Given a project with an Editor member and an ACP agent holding the Admin role
    When the Editor posts to <route> for the agent
    Then the answer is 403 and no token is returned
    And the agent's existing key still works

    Examples:
      | route                                                |
      | /projects/{projectId}/agents/{id}/mcp-agent-key      |
      | /projects/{projectId}/agents/{id}/acp-bridge-token   |

  Scenario: The escalation no longer works end to end
    Given the Editor cannot add a member with the Admin role
    When the Editor tries to mint the Admin agent's key
    Then it is refused, so the Editor still cannot add that member

  Scenario: An agent API key cannot mint credentials
    Given an Admin agent's key
    When it posts to the mint route for itself
    Then the answer is not a success

  Scenario: A project Admin can still mint for an agent in its project
    When a member holding the Admin role mints a key for the Admin agent
    Then a token is returned
