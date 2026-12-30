Feature: Talking to agents from the terminal

  Scenario: A project's agent
    Given an agent whose bridge runs on this computer
    Then a chat with it gets an answer, and more messages get more answers
    And a turn can be paused or stopped, and the conversation renamed and deleted
    And the agent can read what it was asked to work on, but not a person's chat

  Scenario: Reading ACP permission events through MCP
    Given an ACP agent that asks before running a tool in a shared task conversation
    When another agent reads the conversation
    Then it sees the permission request without the raw command
    And after a person rejects it, the transcript shows the choice for that request

  Scenario: Work nobody picked up
    Given an agent with no bridge running
    When it is asked to write a task
    Then the failed conversation can be queued again

  Scenario: An agent of the whole workspace
    Then it is chatted with from anywhere, in the same ways
