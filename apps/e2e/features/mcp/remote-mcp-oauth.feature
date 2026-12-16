@mcp @security
Feature: Remote MCP sign-in with OAuth
  Claude's connector signs in the way an MCP client does: it follows the 401
  challenge to the authorization server, registers itself, sends the user to
  the consent page and trades the code for tokens (OAuth 2.1: authorization
  code with PKCE S256, refresh rotation, revocation, RFC 7591 registration).
  OAuth is on in the e2e stack; PUBLIC_URL is http://localhost, which the API
  accepts for OAuth only because it is loopback.

  Scenario: A client finds the authorization server from the 401 challenge
    When a client posts initialize to /mcp with no credential
    Then the challenge names the protected-resource metadata URL
    And that document names the authorization server and the /mcp resource
    And the server's metadata offers S256 only, with authorization_code and refresh_token

  Scenario: Client registration is bounded by the redirect URI
    When a client registers with a loopback redirect URI
    Then it gets a client id, and a secret only if it is not a public client
    When it registers an http redirect to a real host, an https one off the allow-list,
      a wildcard, no redirect, an unsupported grant type or an unsupported scope
    Then each is answered 400 with an invalid_* error

  Scenario: Authorize refuses what is not safe
    When the request has no code_challenge, the plain method, another resource,
      an unknown client or an unregistered redirect URI
    Then the client is told of the error at its registered redirect URI,
      and an unknown client or redirect is never redirected to

  Scenario: Approving gives tokens that act as the user
    Given a signed-in user and a registered client
    When the user approves on the consent page
    Then the browser goes to the redirect URI with the code and the state
    And the code and verifier buy an access token and a refresh token
    And the access token works on /mcp and list_projects shows the user's project
    And the client is listed in the user's connectors

  Scenario: Denying gives no code
    When the user denies on the consent page
    Then the browser goes to the redirect URI with error=access_denied

  Scenario: The token endpoint holds the line
    Then a wrong code_verifier, a reused code, a changed redirect_uri and another
      resource are each refused

  Scenario: A refresh token is single-use
    When the refresh token is used
    Then new tokens are issued and the new access token works
    And using the old refresh token again is refused with invalid_grant

  Scenario: Revoking the grant ends access
    When the user removes the connector from their list
    Then the access token gets 401 on /mcp and the refresh token is refused
    When a client revokes its refresh token at /oauth/revoke
    Then the access token gets 401 on /mcp

  Scenario: A connector cannot approve or manage connectors
    Given an access token
    When it posts to /oauth/consent or lists the user's connectors
    Then the answer is 401 or 403
