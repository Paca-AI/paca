@initiatives @iam
Feature: Who may see and change initiatives
  initiatives:read and initiatives:write are workspace permissions. They grant
  nothing on the linked work: each project's own permissions decide what of it
  a caller sees.

  Scenario: Without initiatives:read there is no way in
    Given a user with no initiative permission
    Then the sidebar has no Initiatives item and the page says access is missing
    And the API refuses the list, one initiative and creating

  Scenario: A reader sees but cannot change
    Given a user with initiatives:read only
    Then the page shows the initiative with no editing controls
    And the API refuses updating, deleting and linking

  Scenario: Linked work is filtered by each project
    Given an initiative linking tasks of two projects
    And a reader who is a member of only one of them
    Then only that project and its tasks are shown and counted
    And the reader is told some work is hidden, without its name or numbers

  Scenario: A Deny on one initiative hides it from the list too
    Given a role that reads initiatives but denies one of them
    Then that one is missing from the list and cannot be opened

  Scenario: Invalid values are refused and extreme ones do not break the list
    Then a start date after the target date is refused
    And a metric whose ratio cannot be computed has no progress

  Scenario: A writer can only link what they can read, but can always unlink
    Given a writer who is a member of one of two projects
    Then linking the other project or its task is refused
    And unlinking and removing it is allowed

  Scenario: With every linked project hidden, nothing about the work is shown

  Scenario: Task details omit denied initiatives and links through unreadable parents
    Given a viewer can read a task and only one of its two direct initiatives
    And another initiative links its parent which the viewer cannot read
    Then the task endpoint and the page show only the readable direct link

  Scenario: A project role cannot grant initiatives
