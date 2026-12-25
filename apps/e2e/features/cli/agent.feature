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
