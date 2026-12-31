@docs @tasks @notifications
Feature: Ask a teammate to complete a document
  Someone who may create tasks can ask a person of the project to complete a
  document. That person is assigned a task that links to the document, which
  notifies them like any other assignment.

  @authenticated
  Scenario: The teammate is assigned a task that leads to the document
    Given a document "Release plan" and a teammate in the project
    When the user clicks "Ask a teammate to complete" in the document
    And chooses the teammate, writes a message and sets a due date
    And clicks "Create task"
    Then the teammate should have a notification for the task 'Complete “Release plan”'
    And the task should hold the message and the due date
    And its link should open the document, which the teammate can edit

  @authenticated
  Scenario: Someone who may not create tasks is not offered it
    Given a member who may read documents but not create tasks
    When they open the document
    Then "Ask a teammate to complete" should not be offered
