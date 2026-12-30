Feature: Tasks from the terminal

  Scenario: Finding, linking and discussing tasks
    Then a task is found by number and by key
    And links and comments can be added, changed and removed
    And several tasks can be edited or deleted at once

  Scenario: Attachments
    When a file is attached to a task
    Then it is listed with its name and size, and downloads unchanged
    And a list of them longer than a page says so, and can be read to its end
    And a file can be moved into a folder made on the task, and stays attached

  Scenario: The board, and writing with an agent
    Then tasks can be grouped as a board shows them
    And an agent can be asked to write one
