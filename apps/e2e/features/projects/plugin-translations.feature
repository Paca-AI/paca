@projects @plugins @i18n
Feature: Plugin texts in the user's language
  A plugin's manifest can translate the labels and descriptions the app shows
  before the plugin's own code runs. The app uses the text for the user's
  language, then the one for its base language, then the untranslated text. The
  installed plugins are stubbed in these scenarios.

  Background:
    Given a plugin whose labels and descriptions have a Hungarian translation

  @authenticated
  Rule: Switching the language

    Scenario: The sidebar and the task tabs follow the language without a reload
      Given the user opened a task with the app in English
      Then the plugin's page and tab should have their English labels
      When the user switches the app to Hungarian from the user menu
      Then the plugin's page and tab should have their Hungarian labels
      And the page should not have been reloaded

  @authenticated
  Rule: Other places that show a plugin's texts

    Scenario: The role editor shows a permission's translated label and description
      Given the app is in Hungarian
      When the user opens the project's new role dialog
      Then the plugin's permission should have its Hungarian label and description

    Scenario: The automation editor shows a node's translated label
      Given the app is in Hungarian
      When the user opens an automation holding the plugin's trigger
      Then the node and the trigger menu should show its Hungarian label

  @authenticated
  Rule: Languages the plugin does not cover

    Scenario: The base language is used before the untranslated label
      Given the plugin has a "pt" translation and none for "pt-BR"
      When the app is in Brazilian Portuguese
      Then the plugin's page should have its "pt" label

    Scenario: A language without a translation shows the untranslated label
      When the app is in French
      Then the plugin's page should have its English label
