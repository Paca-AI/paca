@projects @access-requests @iam
Feature: Requests for access to a project
  Someone who follows a link into a project they may not open can ask to be let
  in. Those who may add members decide on the project's Team page.

  Scenario: Someone asks, and is let in with a role
    Given a user who is not a member of a project
    When they open a link to the project
    Then they are told that they have no access, without the project's name
    When they ask for access with a message
    Then the project's admin gets a notification that opens the Team page
    And the request is listed there with its message
    When the admin approves it and chooses a role
    Then the user is a member and the request is gone
    And the user gets a notification that opens the project

  Scenario: A declined request does not name the project, and can be repeated
    Given a user who has asked for access to a project
    When the admin declines the request
    Then the user gets a notification that does not name the project
    And they can ask again

  Scenario: A project that does not exist looks the same
    When a user opens a link to a project that does not exist
    Then they see the same page, and asking for access gives the same answer

  Scenario: A member who cannot manage members sees no requests
    Given a pending request for access to a project
    And a member of the project with the Viewer role
    Then the Team page shows them no requests
    And the API refuses to list or decline requests for them
