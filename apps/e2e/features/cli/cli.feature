@cli
Feature: Paca command line
  `paca` (apps/mcp) lets a person or a script manage tasks with an API key made
  in the app. What it writes shows up in the web app, and a script can rely on
  its output and exit codes: 0 done, 1 error, 3 server unreachable, 4 not
  signed in.

  Background:
    Given a project with a task prefix
    And a user who is an Editor of it

  Scenario: Sign in with a key made in the app
    Given the user created an API key on the API Keys page
    When the user passes it to "paca auth login" on stdin
    Then "paca auth status" names the server and the user
    And the key is saved in a file only the user can read, and never printed
    And "paca project list" shows the project

  Scenario: Work on a task from the command line and see it in the web app
    Given the user is signed in on the command line and in the browser
    When the user creates a task with a description, a tag and "@me" as assignee
    Then the command prints the task's address
    And that address opens the task in the web app
    And "paca task list" and "paca task view" show it
    When the user changes its title and status and comments on it
    Then the web app shows the new title, the new status and the comment
    And the open tasks no longer include it, and the closed ones do

  Scenario: No access is not the same as not signed in
    Given another user who is not a member of the project
    When that user views, by key, a task of the project and one that does not exist
    Then both fail with exit code 1 and the same words, so nothing is given away
    Given a Viewer of the project
    When the Viewer lists the tasks, then creates one
    Then the list works, the creation fails with exit code 1, and no task is added

  Scenario: A key the server does not accept
    When the user signs in with a made-up key
    Then the command fails with exit code 4 and saves nothing
    Given the user is signed in on the command line
    When the user's key is revoked in the app
    Then the next command fails with exit code 4 and says how to sign in again

  Scenario: Output and exit codes for scripts
    Given a project with two tasks
    When "paca task list" is piped
    Then stdout has one tab-separated line per task and no header
    And with "--json" it is an array with each task's key, url and status name
    And with "--limit 1" only stderr says that there are more
    And a list without results is empty and succeeds
    And a wrong value exits with 1, an unreachable server with 3 and no sign-in with 4
