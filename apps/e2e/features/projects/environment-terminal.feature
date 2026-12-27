@projects @environments
Feature: Web terminal of an environment
  The full-page terminal
  (routes/_authenticated/projects/$projectId/environments/$environmentId/terminal)
  draws the shell of a running environment. A real shell needs a sandbox
  container, which the stack may not be able to launch, so the environment's
  status, the terminal ticket and the shell behind the WebSocket are stubbed;
  the terminal itself and its frame protocol are real.

  @authenticated
  Scenario: Shell output is drawn and typing reaches the shell
    Given the user already has a stored authenticated session
    And a running environment in the project "E2E_TERM_PROJECT"
    When the user opens the environment's terminal
    Then the terminal shows that it is connected and draws the shell's prompt
    And the shell is told the terminal's size
    When the user types a command and presses Enter
    Then the shell receives it and its output is drawn
    When the window gets narrower
    Then the shell is told the new, smaller width
