@projects @automation
Feature: Import an n8n workflow
  "Import from n8n" on the Automation page turns one exported n8n workflow
  into one inactive automation. The file is previewed first: every n8n node
  with the Paca node it becomes, the connections and their branches, warnings,
  and the names of secrets that were left out. A workflow with anything Paca
  cannot do is not imported in part. Importing needs workflows:write, like
  creating an automation.

  Background:
    Given the user has signed in
    And the user is on the Automation page of a project

  @authenticated
  Scenario: A supported workflow becomes an inactive automation
    Given an n8n workflow with a schedule, an IF node, an HTTP request on its true output and a wait on its false output
    And the HTTP request has an "Authorization" header
    When the user chooses the file in "Import from n8n"
    Then the preview should show the Paca node of each step and the branch each connection follows
    And it should say that the "Authorization" header has to be entered again, without showing its value
    When the user imports it and opens the automation
    Then the builder should show the 4 nodes and 3 connections
    And the automation should be inactive, with the schedule as a cron expression
    And the value of the header should not be stored

  @authenticated
  Scenario: A workflow with unsupported steps is not imported
    Given an n8n workflow with a Slack node and a disabled node
    When the user chooses the file in "Import from n8n"
    Then the preview should name both nodes and why they are not supported
    And "Import" should be disabled
    And the project should have no automations

  @authenticated
  Scenario: An automation with the same name is not replaced
    Given the project has an automation named "Morning triage"
    And an n8n workflow named "Morning triage"
    When the user chooses the file in "Import from n8n"
    Then the dialog should say the name is taken and "Import" should be disabled
    When the user enters "Morning triage 2" and imports the workflow
    Then the Automation page should list both automations
