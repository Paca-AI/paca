@projects @project-groups @iam
Feature: Project groups
  A project group is a name that projects are filed under. Its name is shown
  only to people who can see a project in it or who hold a permission on it.
  What the members of a group may do is in iam/project-group-access.feature.

  Scenario: Create a group, fill it, and find a project through its star
    Given the administrator is on the Projects page
    When they create a group and create a project in it
    And they move an existing project into the group from the project's menu, and confirm
    Then the group lists both projects and counts 2
    When they star the moved project
    Then it is also listed under "Starred"
    And the project switcher lists it under "Starred" with the name of its group
    And choosing it in the switcher opens the project

  Scenario: Renaming a group, and deleting it keeps its projects
    Given a group that holds a project
    When the administrator renames the group and then deletes it
    Then the project is listed under "No group"

  Scenario: The page lists more projects than one page holds
    Given a group that holds more projects than one page
    And a member of a project without a group who holds projects:read
    When they scroll to the end of the Projects page
    Then all projects of the group are listed, and the project without a group after them

  Scenario: An external user sees only the group of their own project
    Given two groups that each hold a project
    And a user who is a member of only one of these projects
    Then the Projects page shows that group with only their project counted
    And it offers no way to change groups, move the project or create one
    And the other group's name is in no answer of the API

  Scenario: A workspace without groups looks as before
    Given a user who sees one project and no group
    Then the Projects page shows one list called "All projects"
    And the project switcher lists the project under "Your Projects"

  Scenario: A group lead creates projects in groups only
    Given a role made with the three project group switches of the role editor
    And a user who holds this role
    Then they can create a group and a project in it
    And the create dialog asks them to choose a group and does not offer "No group"
    And the API refuses a project without a group

  Scenario: Moving a project needs the right to assign every role in it
    Given a group lead who may edit a project but assign only one of its roles
    When they move the project into a group, and confirm
    Then they are told which right is missing and the project stays where it was
