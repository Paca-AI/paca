@iam @non-member-actions
Feature: Actions that need a project membership
  Chatting with a project's agents and commenting need an active membership
  in the project, not only the actions. A workspace-wide role such as the
  super admin's "*" lets an account open every project without making it a
  member, so for such an account the UI keeps the project readable, disables
  these actions and explains why, with a link to the project's Team page.
  GET /projects/{id}/members/me/permissions reports the membership as
  "member". The API still refuses the action with 403
  PROJECT_MEMBERSHIP_REQUIRED (#950).

  Rule: A user with full workspace access who is not a member

    Background:
      Given a project with a task, created by the admin
      And a user whose only role is a workspace role granting "*"

    Scenario: The permissions endpoint reports the membership
      Then "my permissions" for the project report member false for the user
      And member true for the admin, who created the project

    Scenario: The task's comment box is replaced by an explanation
      When the user opens the task
      Then the task is shown
      And the comments area says the user is not a member of the project and links to the Team page
      And posting a comment over the API answers 403 PROJECT_MEMBERSHIP_REQUIRED

    Scenario: Starting a conversation is disabled with an explanation
      When the user opens the project's new conversation page
      Then the page says chatting with the project's agents needs a project membership

    Scenario: Opening a conversation shows the same explanation
      When the user opens a conversation of the project by its address
      Then the page says chatting with the project's agents needs a project membership
      And it does not say the user lacks permission to view the conversation

  Rule: A project member

    Scenario: The admin who created the project sees the comment box
      When the admin opens the task
      Then no membership explanation is shown
