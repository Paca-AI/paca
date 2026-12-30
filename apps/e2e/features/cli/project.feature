Feature: Projects and what they are made of, from the terminal

  Scenario: A project's life
    When a project is created, edited, given a picture and starred
    Then it is found by search, with its activity and figures
    And it can be moved into a project group whose members take workspace roles
    And it can be deleted
    And testing a Jev model that cannot be reached says why

  Scenario: Statuses, types, custom fields and sprints
    Then each can be created, changed, made the default or completed, and deleted

  Scenario: Views
    Then a view can be created, configured, ordered and given task positions

  Scenario: Members and roles
    When a role is written, checked and tried out
    Then a member can be added with it, changed and removed
    And someone outside can ask to be let in, which is listed and declined
