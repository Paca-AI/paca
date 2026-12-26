Feature: Documents from the terminal

  Scenario: Folders, Markdown and versions
    Then folders are listed a level at a time, and documents show their folder
    And a document is read and written by path, searched, edited and exported
    And it can be pulled to files, changed there and pushed back

  Scenario: Comments and pictures
    Then a document can be commented on and hold pictures
