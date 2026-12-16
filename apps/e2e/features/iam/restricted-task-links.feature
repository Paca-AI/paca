@iam @restricted-task-links
Feature: Links to tasks a role hides
  A task's link list names the task at the other end of
  each link. When the caller's role hides that task, the link is still listed so
  the member sees it exists, but the task comes back as a bare reference: no
  title, number, status or type, and nothing to open or edit.

  Background:
    Given the user already has a stored authenticated admin session
    And a project with tasks in an open sprint and a closed sprint
    And a public task in the open sprint linked to a sibling in the open sprint and to a secret task in the closed sprint
    And a member who reads and writes only the open sprint's tasks

  Scenario: The link is listed but the hidden task is a bare reference
    When the member lists the public task's links
    Then both links are listed and the total is 2
    And the sibling is shown in full
    And the secret task is marked restricted with no title, number, status or type

  Scenario: The title is nowhere in the response
    When the member lists the public task's links
    Then the response text does not contain the secret title

  Scenario: An admin sees the full task in the same link
    When the admin lists the public task's links
    Then the secret task is not restricted and has its title

  Scenario: The task page shows a locked row
    When the member opens the public task
    Then the sibling's title is visible
    And one "Restricted task" row is shown and the secret title is not
    And clicking the locked row does not leave the task

  Scenario: A member cannot link to a task the role hides
    When the member links a readable task to the secret task
    Then the request is refused with 403 and the response does not contain the secret title
    And linking to an id that does not exist is refused the same way
    And no link was created

  Scenario: A member can still link to a task the role reads
    When the member links a readable task to another readable task
    Then the link is created and the response shows the linked task in full
