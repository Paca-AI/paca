@realtime @notifications @plugins
Feature: Questions and automation alerts reach plugins
  A plugin can deliver a person's notifications somewhere else, such as a chat
  app. For that, core publishes an event to the plugin stream next to the
  notification it puts in the person's inbox. The event names the recipient,
  carries the text and links to the task or conversation.

  Specs: tests/realtime/notification-plugin-events.spec.ts. They read the
  stream with `docker exec`, so they skip themselves when the e2e Valkey
  container is not reachable.

  Scenario: An automation's notify action
    Given an automation that notifies the assignees with "Ready for review"
    When a task assigned to the user moves to "In Progress"
    Then the bell shows the automation's message
    And plugins receive one "notification.automation" event for the user
    And it carries the task's title, the message and a link to the task

  Scenario: An agent asks a question in a project chat
    Given the user has a chat with a project agent
    When the agent asks "Which color?"
    Then the bell shows that the agent asked a question
    And plugins receive one "notification.question" event for the user
    And it carries the agent's name, the question and a link to the conversation

  Scenario: An agent asks a question that can't be read
    Given the user has a chat with a project agent
    When the agent's question arrives with a damaged question block
    Then plugins still receive one "notification.question" event for the user
    And it has no message
