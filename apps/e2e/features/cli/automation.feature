Feature: Automations, initiatives and moving things, from the terminal

  Scenario: An automation
    When a trigger and an action are added, joined and activated
    Then a new task runs it, and the run and its steps are listed

  Scenario: An initiative
    Then it can gather a project and its tasks, and let them go

  Scenario: Bundles and exports
    Then agents and automations can be exported and imported into another project
    And a project can be exported to a file
