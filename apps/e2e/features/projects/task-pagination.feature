@projects @pagination
Feature: Task list cursors

  Scenario: A client truncates the next page cursor
    Given I have a project with two tasks
    And I request the first page of one task
    When I drop the last character of the next page cursor
    Then the project task list and my assigned task list both return HTTP 400 with BAD_REQUEST
    And using the original cursor on the project returns the other task
