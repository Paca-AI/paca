Feature: One's own account from the terminal

  Scenario: Profile and notifications
    Then a person can change their profile and picture
    And read their notifications and choose which to get

  Scenario: About the server
    Then its health, version, releases and branding can be asked for

  Scenario: What has no command of its own
    Then any API path and any MCP tool can be called
