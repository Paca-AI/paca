Feature: Environments and page comments from the terminal
  On a stack that can start sandboxes.

  Scenario: A sandbox's life
    When an environment is created and runs
    Then its folders, SSH keys and forwarded ports can be managed
    And comments pinned to a page on a port can be answered, resolved and made into tasks
    And whoever such a task is assigned to is notified
    And a coding CLI that is not signed in there is reported as such
    And it can be restarted, stopped, started and deleted
