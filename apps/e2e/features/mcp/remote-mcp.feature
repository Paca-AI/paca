@mcp @security
Feature: Remote MCP over HTTP
  The mcp-http service (apps/mcp, `serve-http`) is reached through the gateway
  at /mcp. Each caller signs in with their own user API key as a Bearer token,
  and every tool call runs as that user, so the API's permission checks stay
  the only authority.

  Scenario: The endpoint is reachable through the gateway
    When anyone asks GET /mcp/healthz
    Then the answer is 200 with status ok

  Scenario: A request without a valid key is refused
    When a client posts initialize with no key, a made-up key, or a revoked key
    Then the answer is 401 with a WWW-Authenticate Bearer challenge
    And the challenge names the protected-resource metadata URL

  Scenario: A user's key opens a session and lists tools
    Given a user with an API key
    When the client initializes with the key
    Then a session id is returned
    And tools/list returns Paca tools but none that work on the server's disk

  Scenario: Tool calls run as the key's owner
    Given a project created by the admin and a second user who is not a member
    When each user's key calls list_projects
    Then only the admin's session shows the project

  Scenario: A caller drops the padding from a task cursor
    Given two finished tasks and one open task
    When the caller lists finished tasks one at a time with list_tasks
    And requests the next page with the same statusId and pageSize but no trailing "=" on the cursor
    Then the two pages contain both finished tasks and no open task
    And the second page has no next cursor

  Scenario: A session id is not a credential
    Given a session opened with one user's key
    When another user's key presents that session id
    Then the answer is 404

  Scenario: Tools that work on the server's disk are refused by name
    When a session calls pull_docs
    Then the tool answers with an error saying it is not available remotely

  Scenario: A partially applied automation update skips activation
    Given an inactive automation
    When update_automation requests activation with a valid connected graph and one invalid node
    Then the reply identifies the failed node and says activation was skipped
    And the valid nodes and edge are saved but the automation stays inactive
    And a subsequent activation without edits succeeds

  Scenario Outline: Unsafe requests are refused before any work is done
    When a client sends <request>
    Then the answer is <status>

    Examples:
      | request                                  | status |
      | a browser Origin other than the public   | 403    |
      | a query string                           | 400    |
      | a non-initialize message with no session | 400    |

  Scenario: Pause and resume an automation
    Given a user has created and activated an automation through MCP
    When the user calls update_automation with status inactive
    Then get_automation lists it under inactive and no longer under active
    And the user can resume it by setting status active

  Scenario: A key may hold only a limited number of sessions
    Given a key that already holds the allowed number of sessions
    When it initializes once more
    Then the answer is 429
    And closing one session lets it open another
