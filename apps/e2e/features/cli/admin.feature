Feature: Administering the workspace from the terminal

  Scenario: People, roles, service accounts and workspace agents
    Then each can be created, changed, given roles and removed

  Scenario: Settings and single sign-on
    Then branding, redirect addresses, the sign-in policy and providers can be changed

  Scenario: Plugins
    Then a plugin can be installed from the marketplace, upgraded, disabled and removed
