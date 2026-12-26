@projects @import @jira
Feature: Importing a Jira Cloud project
  Someone allowed to create and import projects can bring a Jira Cloud
  project into a new Paca project, from the home page. A wizard asks for the
  Jira connection, the new project's name and prefix, and who each Jira person
  is in Paca. The import then runs in the background, and its page shows the
  progress and, at the end, a report (#985).

  The e2e stack has no Jira site to import from. What Jira would answer is
  stubbed in the browser, and settled imports are written to the database. A
  whole import is covered by the API's own tests, against a fake Jira.

  Rule: Who can import

    Scenario: Creating projects isn't enough to import one
      Given a user who can create projects but not import them
      When the user opens the home page
      Then "New Project" is shown and "Import from Jira" is not
      And the import page says which permission is missing
      And the API answers 403 to a preview and to a start

  Rule: What the API refuses

    Scenario Outline: A site that isn't Jira Cloud
      When the admin asks for a preview of a project on <site>
      Then the API answers 422 IMPORT_SOURCE_INVALID

      Examples:
        | site                       |
        | jira.example.com           |
        | http://127.0.0.1:8080      |
        | atlassian.net.example.com  |

    Scenario: A Paca user who doesn't exist
      When the admin starts an import that maps a Jira person to an unknown Paca user
      Then the API answers 400 and names the Jira account
      And no project is created

  Rule: The wizard

    Scenario: The home page leads to the wizard, which explains a wrong site
      When the admin chooses "Import from Jira" on the home page
      And continues with a site that isn't Jira Cloud
      Then the first step says to use a Jira Cloud address

    Scenario: From the connection to the finished import
      Given Jira describes a project with a person matched by email and one who isn't
      When the admin connects
      Then the project step shows the issue types, statuses, name and prefix from Jira
      When the admin goes on and chooses a Paca user for the unmatched person
      And starts the import with a prefix another project uses
      Then the wizard goes back to the project step, with the error on the prefix
      When the admin changes the prefix and starts the import
      Then only the choice that differs from the email match is sent
      And the import's page opens and still shows after a reload

  Rule: The import's page

    Scenario: A finished import shows its counts and what was left out
      Given a finished import with attachments and custom field values that were left out
      And issues that only some people could see in Jira
      When the admin opens its page
      Then it shows how much was imported, attachments and custom fields included
      And the report starts with the issues more people can see now
      And it lists what was left out, what is never imported and who wasn't matched
      And "Open project" leads to the new project

    Scenario: Retrying a failed import
      Given a failed import whose saved credentials can't be read
      When the admin retries it
      Then the server tries again and the page shows why it failed, without a reload

    Scenario: An import is only visible to people who can read its project
      Given a finished import
      When a user outside the project asks the API for it
      Then the API refuses
