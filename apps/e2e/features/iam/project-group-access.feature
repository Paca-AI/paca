@iam @project-groups
Feature: Access through a project group
  Somebody who is added to a project group has the roles they got there in every
  project of the group, also in projects that join it later. These roles are
  separate from the ones given in a project itself: taking the member out of the
  group, or the project, ends the former and leaves the latter as they are.

  Background:
    Given a project group that holds two projects
    And a workspace role "WORK" that lets its holder see a project and its tasks

  Scenario: One addition gives access to every project of the group, also to later ones
    Given a user without any project
    When the administrator adds them to the group with "WORK" on the group's page
    Then the dialog said that this reaches 2 projects and every project added later
    And both projects are on the user's Projects page and in the project switcher after they open one
    When the administrator creates a project in the group
    Then it is on the user's Projects page too

  Scenario: Another role in the group applies at once
    Given a member of the group who may only read tasks
    When the administrator gives them a role that writes tasks in the group's change-role dialog
    Then the member can create a task in a project of the group

  Scenario: Leaving the group ends the access in a tab that is already open
    Given a member of the group who also holds a role in one of the projects itself
    And they have the other project open
    When the administrator removes them from the group
    Then the open project says that they have no access, and offers to ask for it
    And their Projects page lists the project with the role of its own, and no other

  Scenario: The Team page tells the roles through the group apart
    Given a member of the group who also holds a role in one of the projects itself
    Then that project's Team page lists both roles, the one of the group apart
    And in place of "Remove" the member's menu says that they can only be removed in the group
    When the administrator takes away the role in the project itself
    Then the member keeps the access through the group

  Scenario: The description of a member of the group is edited from their menu
    Given a member of the group
    When the administrator edits their description from the member's menu on a project's Team page
    Then the description is still there after a reload

  Scenario: Moving a project changes who has access, after a question
    Given a member of the group and a member of another group
    When the administrator moves a project from the first group to the second one
    Then a question says who gets and who loses access, and cancelling it changes nothing
    When they confirm it
    Then only the member of the second group can open the project
    When they take the project out of its group
    Then neither of them can open it

  Scenario: A group with members, and a role a group uses, cannot be deleted
    Given a member of the group holding "WORK"
    When the administrator deletes the group
    Then they are told to remove its members first
    When they delete "WORK"
    Then they are told that a project group uses the role
    And the member still has access

  Scenario: A group lead hands out the roles they may assign, in their group only
    Given a lead who may change the group and assign "WORK" in it
    Then on the group's page they can add a member with "WORK"
    But not with another role, and they are told so
    And the API refuses them any member of another group

  Scenario: A lead who may not see the users is told so
    Given a lead whose workspace role does not include users:read
    When they open the "Add member" dialog
    Then it says that they are not permitted to see the users

  Scenario: A member learns nothing about other groups
    Given a member of the group
    Then they are not told who the members of the group are
    And the other group is in no answer of the API, and its page says it does not exist

  Scenario: An agent joins only the projects it is allowed in
    Given an agent that is allowed in one of the two projects and is a member of the group
    Then it is a member of that project only, and the group's page marks it as limited
    When the administrator also allows it in the other project
    Then it is a member of both
    When the administrator deletes it from the agents of one project
    Then it is in no project and not in the group

  Scenario: Members with the same name, and long role names, can be told apart on a phone
    Given two members of the group with the same full name, one with two long role names
    When the administrator opens the group's page on a phone
    Then each member has their username below the name
    And no role name is cut off
