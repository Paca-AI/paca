Feature: Files from the terminal

  Scenario Outline: A file's life in <files>
    When a file is uploaded into a new folder
    Then it is listed with its size and downloads unchanged
    And it can be starred, renamed, moved, trashed, restored and purged

    Examples:
      | files               |
      | a project's files   |
      | the workspace files |
