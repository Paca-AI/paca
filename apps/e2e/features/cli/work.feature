Feature: Working from the terminal
  Everyday work with the paca CLI, naming things the way a person would.

  Background:
    Given the CLI signed in with an API key, in a new project

  Scenario: A project is planned and filtered by name
    When a sprint and tasks are created with names for status, type and assignee
    Then each list filter leaves out what does not match it
    And "none" finds the tasks without a sprint or an assignee
    And a task is shown and changed by its number
    And the web app shows the task, its status and its comment

  Scenario: Views and boards
    When views are created, listed and reordered without naming a context
    Then they are the backlog's, and a sprint's or the timeline's when asked for
    And the board can be split into swimlanes

  Scenario: An edit changes only what it is given
    When one field of Git settings, a role, a sign-in provider and a profile is changed
    Then the other fields are as they were

  Scenario: A document is written, edited and mirrored as Markdown
    When Markdown is written to a path, twice
    Then the second write changes nothing
    And writing over a stale version is a conflict
    And the document can be edited, searched, pulled and pushed
    And the web app shows the result

  Scenario: Files
    When a file is uploaded and downloaded
    Then it is unchanged, and an existing file is not overwritten

  Scenario: Failures and the raw API
    Then a missing item, an unreachable server and a bad key have their own exit codes
    And "paca api" reaches an endpoint of the current project
