Feature: Signing the paca CLI in
  The CLI signs a person in with OAuth in their browser, or with an API key.

  Scenario: Signing in through the browser, and out again
    Given someone signed in to the web app
    When they run "paca auth login" and approve the request in the browser
    Then the CLI works as them, and only they can read the stored sign-in
    And an expired access token is renewed with a new refresh token
    And the CLI is listed under their connected apps
    When they run "paca auth logout"
    Then the grant is revoked at the server and the CLI is no longer listed

  Scenario: Turning the sign-in down
    When they run "paca auth login" and deny the request in the browser
    Then the CLI says it was refused and stays signed out

  Scenario: Signing in with an API key
    Given an API key
    When a wrong key is given to "paca auth login --with-api-key"
    Then nothing is stored
    When the right key is given
    Then the CLI works with it, or with PACA_API_KEY without storing anything
    And it stops working once the key is revoked
