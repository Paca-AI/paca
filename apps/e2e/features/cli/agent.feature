Feature: Running an agent on this computer
  "paca agent bridge" runs a coding CLI for an ACP agent.

  Scenario: Signed in with OAuth
    Given an ACP agent
    When this computer signs in as the agent and its bridge is started by handle
    Then a chat with the agent gets the coding CLI's answer, also in the web app
    And the coding CLI is given Paca's tools without any secret
    When the sign-in is disconnected under connected apps
    Then the agent's bridge is disconnected, says to sign in again and stops

  Scenario: A bridge token from before
    Given the environment variables of the old paca-acp-bridge program
    When "paca agent bridge" is started
    Then a chat with the agent gets the coding CLI's answer

  Scenario: Auto-approve is off
    Given an ACP agent with auto-approve off and its bridge
    When the coding CLI asks for permission in a chat
    Then the conversation shows the command and the options, and the agent waits
    And the person who started the chat gets a notification
    And neither the agent nor an API key can answer
    When a signed-in person rejects it
    Then the coding CLI is told so, and the conversation says who answered
    And the notification is marked read
    And the request cannot be answered again
    When the coding CLI asks again and the turn is stopped
    Then the request is cancelled

  Scenario: An agent that an automation started asks for permission
    Given an ACP agent with auto-approve off and its bridge
    And an automation that starts the agent when a task's status changes
    When the task's status changes and the coding CLI asks for permission
    Then the person who made the automation gets a notification
    When they answer the request
    Then the notification is marked read, and the automation's run is completed

  Scenario: A permission request is answered on the conversation's page
    Given an ACP agent and its bridge
    When the user turns "Auto-approve permission requests" off in the agent's settings
    And the coding CLI asks for permission in a chat
    Then the conversation shows a request with the command, "Allow once" and "Reject"
    When the user clicks "Reject"
    Then the request says who chose "Reject", and the agent goes on
    When the coding CLI asks again and the user stops the turn
    Then the request says it was closed without an answer

  Scenario: Auto-approve is on
    Given an ACP agent with the default settings and its bridge
    When the coding CLI asks for permission in a chat
    Then it is approved without asking anybody

  Scenario: An agent's settings, tools, skills and variables
    Given an agent that Paca runs
    When it is edited, given a picture, an MCP server, a skill and a variable
    Then each is listed by name, can be changed and removed
    And a variable's value is never shown again
    And the agent can be deleted

  Scenario: The catalogs
    Then the models, skill templates and coding CLI skills can be listed

  Scenario: Signing a coding CLI in with an account
    When "paca agent auth" is run for a provider
    Then it lists the provider's sign-in methods and uses the account one
