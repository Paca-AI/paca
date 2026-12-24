@projects @interactions @views @quick-filters
Feature: Quick filters — a configurable bar above Backlog, Sprint and Timeline views
  Every view that lists tasks has a quick filter bar. Its fields are chosen in
  the view settings ("Quick filters" tab) and saved with the view's config
  (`quick_filters`, a list of keys in display order), personally or for
  everyone, like any other view setting. Until a view picks its fields the bar
  offers Assignee, Type, Status and Epic.

  Every field a view can filter on can be added to the bar: Assignee,
  Reporter, Type, Status, Epic, Sprint, Priority, Tags, Start Date, Due Date, Story Points, and
  each custom field of the project. A value picked in the bar is not part of
  the view's config: it lives in the address bar (so a link reproduces the
  list), narrows the view, and replaces the view's own saved filter on that
  field while it is on. A value in the address bar for a field the bar does not
  list is ignored, so a filter the user can neither see nor clear never applies.

  The Epic dropdown is the same dropdown the task detail uses for a task's epic:
  a server-side search box and a scrolling list of epics (with "No epic" first
  in the bar).

  Background:
    Given the user is signed in as an admin
    And a project with a custom "Component" select field (Frontend, Backend), a custom "Notes" text field and a custom "Review" date field
    And the project's backlog has the tasks "QF_A", "QF_B" and "QF_C"

  Rule: The fields of the bar are chosen in the view settings

    Scenario: The Quick filters tab lists every filterable field
      When the user opens the view settings and selects the "Quick filters" tab
      Then "Assignee", "Type", "Status" and "Epic" are checked
      And "Reporter", "Sprint", "Priority", "Tags", "Start Date", "Due Date", "Story Points", "Component" and "Notes" are listed unchecked

    Scenario: Adding fields to the bar and saving
      When the user checks "Priority" and "Component" on the "Quick filters" tab
      And the user saves the settings for themselves
      Then the quick filter bar offers "Priority" and "Component" after "Status"
      And the view's personal config lists "priority" and "cf:component"
      And after a page reload the bar still offers them

    Scenario: The bar always lists at least one field
      Given the view's personal config lists only "status"
      When the user unchecks "Status" on the "Quick filters" tab
      Then "Status" stays checked

    Scenario: Returning to the default fields
      Given the view's personal config lists "tags"
      When the user clicks "Use default fields" on the "Quick filters" tab
      Then the view's saved list is cleared and the bar offers "Type" and "Status" again

    Scenario: A bar saved with only a deleted custom field shows the defaults
      Given the view's personal config lists only a custom field that no longer exists
      Then the bar offers "Type" and "Status"

    Scenario: The bar lists the fields in the order the view saved
      Given the view's personal config lists "status" then "type"
      Then the bar shows "Status" before "Type"

    Scenario: The API drops blank and repeated keys but keeps the order
      When a personal config is saved with the keys "status", " status", "", "cf:notes"
      Then the view's config lists "status" then "cf:notes"

  Rule: Each field narrows the view

    Background:
      Given the view's personal config lists every field

    Scenario: Priority
      When the user picks "Critical" in the "Priority" dropdown
      Then only "QF_A" is listed
      And the address bar carries "priority=4"

    Scenario: Tags
      When the user types the tag "urgent" in the "Tags" filter
      Then only "QF_A" is listed

    Scenario: Due date range
      When the user sets the "Due Date" filter to start on 2026-06-01
      Then only "QF_B" is listed

    Scenario: Story points range
      When the user sets the "Story Points" filter minimum to 5
      Then only "QF_A" is listed

    Scenario: A select custom field
      When the user picks "Frontend" in the "Component" dropdown
      Then only "QF_B" is listed

    Scenario: A text custom field
      When the user types "gateway" in the "Notes" filter
      Then only "QF_C" is listed

    Scenario: A date custom field
      Given "Review" was picked on the task page as 2026-03-12 for "QF_A" and as 2026-06-12 for "QF_B"
      When the user sets the "Review" range to start on 2026-06-01
      Then only "QF_B" is listed
      When the user sets the range to end on 2026-06-05
      Then no task is listed
      When the user sets the range to end on 2026-06-12
      Then only "QF_B" is listed

    Scenario: Sprint
      Given the view is grouped by status
      And the project has a sprint "QF_SPRINT" holding the task "QF_IN_SPRINT"
      When the user picks "QF_SPRINT" in the "Sprint" dropdown
      Then only "QF_IN_SPRINT" is listed

    Scenario: Sprint is not offered on a view grouped by sprint
      Given the view is grouped by sprint, as the default backlog table is
      And the view's personal config lists "sprint" and "status"
      Then the bar offers "Status" but not "Sprint"

    Scenario: Several fields narrow together, and Clear filters resets them all
      When the user picks "Critical" in "Priority" and "Backend" in "Component"
      Then only "QF_A" is listed
      When the user clicks "Clear filters" in the bar
      Then "QF_A", "QF_B" and "QF_C" are listed and the address bar carries no filter

  Rule: A link reproduces the filtered list

    Scenario: A link with a quick filter applies it
      Given the view's personal config lists "priority"
      When the user opens the backlog with "?priority=4"
      Then only "QF_A" is listed
      And the "Priority" dropdown shows one picked value

    Scenario: A link for a field the bar does not list is ignored
      Given the view's personal config lists only "status"
      When the user opens the backlog with "?priority=4"
      Then "QF_A", "QF_B" and "QF_C" are listed
      And the bar has no "Clear filters" button

  Rule: The Epic filter is the task detail's epic dropdown

    Background:
      Given the project has the epics "QF_EPIC_ONE" and "QF_EPIC_TWO"
      And "QF_A" is under "QF_EPIC_ONE", "QF_B" is under "QF_EPIC_TWO" and "QF_C" has no epic

    Scenario: Picking an epic in the bar
      When the user opens the "Epic" dropdown
      Then a search box and both epics are offered
      When the user picks "QF_EPIC_ONE"
      Then only "QF_A" is listed

    Scenario: Tasks under no epic
      When the user picks "No epic" in the "Epic" dropdown
      Then only "QF_C" is listed

    Scenario: Searching the epics
      When the user types "TWO" in the "Epic" dropdown's search box
      Then only "QF_EPIC_TWO" is offered

    Scenario: The task detail's epic field uses the same dropdown
      When the user opens the task "QF_A" and opens its epic field
      Then the same search box is shown, with "Remove epic" and the other epics
      When the user picks "QF_EPIC_TWO"
      Then "QF_A" is under "QF_EPIC_TWO"
