@projects @plugins @task-detail
Feature: Plugin tabs in the task detail's side pane
  A plugin can register a component at the "task.detail.tab" extension point.
  It becomes a tab next to "Activity" in the right-hand pane of the task
  detail, in the dialog and on the full page. The component is loaded when its
  tab is first opened and stays mounted while the same task is shown. The
  installed plugins and their frontend bundle are stubbed in these scenarios.

  @authenticated
  Rule: The pane without plugin tabs

    Scenario: The pane keeps its plain title when no plugin adds a tab
      Given no installed plugin registers a "task.detail.tab"
      When the user opens a task
      Then the activity pane should have no tab list
      And the comment editor should be displayed

  @authenticated
  Rule: Plugin tabs

    Background:
      Given a plugin registers the tabs "Notes" (order 20) and "Time" (order 10)

    Scenario: Tabs follow Activity by order, and nothing is loaded until opened
      When the user opens a task
      Then the tabs should be "Activity", "Time" and "Notes"
      And "Activity" should be selected
      And the plugin's bundle should not have been requested

    Scenario: Opening a tab loads the component with the task's context
      When the user opens the "Time" tab
      Then the component should receive the project id, the task id and canEdit
      And the comment editor should not be displayed

    Scenario: An unsent comment and a half-filled plugin form survive switching
      Given the user typed a comment without sending it
      When the user types into the form on the "Time" tab
      And goes to "Activity" and back to "Time"
      Then the comment and the form should still hold what was typed

    Scenario: The timeline is still at its newest entry after switching tabs
      Given a task whose comments do not fit in the pane
      When the user opens the "Time" tab, a comment is added, and the user returns to "Activity"
      Then the timeline should be scrolled to the newest comment

    Scenario: Tabs arriving after the timeline leave it at its newest entry
      Given a task whose comments do not fit in the pane
      When the plugins load after the comments and the tabs make the header taller
      Then the timeline should be scrolled to the newest comment

    Scenario: The task dialog has the tabs, and another task opens on Activity
      Given the user opened the "Time" tab in a task's dialog
      When the user closes it and opens another task
      Then "Activity" should be selected

    Scenario: Going from a task to its subtask opens on Activity
      Given the user typed into the form on the "Time" tab of a task with a subtask
      When the user opens the subtask from the task's page
      Then "Activity" should be selected
      And the form on the "Time" tab should be empty

    Scenario: A plugin that fails to load does not break the pane
      Given the plugin's bundle cannot be loaded
      When the user opens the "Time" tab
      Then an error naming the plugin should be displayed
      And the comment editor should be displayed again under "Activity"

  @authenticated
  Rule: Visibility

    Scenario: A tab hidden by the administrator is not listed
      Given the plugin's tabs are hidden in the extension point settings
      When the user opens a task
      Then the activity pane should have no tab list

    Scenario: A tab needing a permission is listed only for those who hold it
      Given the "Time" tab requires "tasks:write"
      When a member without that permission opens a task
      Then the tabs should be "Activity" and "Notes"
      And the "Notes" component should be told the user cannot edit
      When a member with that permission opens the task
      Then the tabs should be "Activity", "Time" and "Notes"

    Scenario: The tabs are listed in the plugin settings
      When the user opens the "Extension Point Layout" tab of the plugin settings
      Then "Time" and "Notes" should be listed under "Task Detail Tab"
