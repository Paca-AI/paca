Feature: Board and table views load in one request, paged per cell

  A view is read with a single request. The view's initial size and page size
  apply to each column of each swimlane.

  Background:
    Given a project with tasks spread over two statuses and two priorities
    And views with an initial size of 2 and a page size of 2

  Scenario: A board with swimlanes pages each cell on its own
    When I open the board with swimlanes
    Then each cell shows at most 2 cards
    And the view was read with one request and no per-column requests
    When I press "View more" in one cell
    Then only that cell shows more cards

  Scenario: An expanded cell keeps its size when the view is read again
    Given I have pressed "View more" in one cell
    When a task is added by someone else
    Then the cell still shows as many cards as before

  Scenario: A table with swimlanes pages each band on its own
    When I open the table with swimlanes
    And I press "View more" in one band
    Then only that band shows more rows

  Scenario: A table without swimlanes pages each group on its own
    When I open the table without swimlanes
    Then each group shows at most 2 rows
    And "View more" adds 2 rows to that group

  Scenario: Columns that come from the data arrive with the view
    When I open a board grouped by tags
    Then there is a column for every tag, and a task with two tags is in both

  Scenario: A card dragged to another swimlane stays there
    When I drag a card to another swimlane
    Then it is in that swimlane, also after a reload
