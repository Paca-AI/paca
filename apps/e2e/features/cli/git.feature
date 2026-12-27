Feature: Git from the terminal
  A stand-in Git provider plugin takes the place of GitHub.

  Scenario: A repository and its pull requests
    Given a connection to the provider and a linked repository
    Then it can be cloned, read and searched by its owner/name
    And issues and pull requests can be opened, discussed, reviewed and merged
    And a task can be given a branch and a pull request

  Scenario: An agent's identity
    Then an agent can be given a Git identity and triggers of its own

  Scenario: The workspace's connections
    Then an administrator can connect the provider for every project
