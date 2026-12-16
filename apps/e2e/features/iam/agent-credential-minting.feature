@iam @security
Feature: Minting an agent credential is bounded by role assignment
  A key or bridge token lets its holder act with the agent's roles
  (docs/architecture/authorization.md, "Minting a key is bounded by role
  assignment"). agents:write alone must not let ADMIN, which holds no
  roles:assign, borrow the authority of a global agent holding a higher role.

  Scenario Outline: ADMIN cannot mint a credential for a SUPER_ADMIN global agent
    Given a global ACP agent holding SUPER_ADMIN with a working key
    And a user holding only ADMIN
    When the user posts to <route> for the agent
    Then the answer is 403 and no token is returned
    And the agent's existing key still works

    Examples:
      | route                                                       |
      | /admin/agents/{id}/mcp-agent-key                            |
      | /admin/agents/{id}/acp-bridge-token                         |
      | /projects/{projectId}/agents/{id}/mcp-agent-key             |
      | /projects/{projectId}/agents/{id}/acp-bridge-token          |

  Scenario: The escalation through an invited agent no longer works
    Given ADMIN created a project and invited the SUPER_ADMIN agent into it
    When ADMIN tries to mint the agent's key through the project route
    Then ADMIN cannot grant itself SUPER_ADMIN

  Scenario: An API key cannot mint agent credentials
    Given a SUPER_ADMIN user's API key
    When it posts to the mint route
    Then the answer is not a success

  Scenario: SUPER_ADMIN can still mint, and a project admin can mint for a project agent
    When SUPER_ADMIN mints a key for the global agent
    Then a token is returned
    When ADMIN mints a key for a project agent it created
    Then a token is returned
