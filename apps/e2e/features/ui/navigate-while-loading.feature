Feature: Navigating away while a page is still loading
  As a user
  I want to go where I navigated, even if the current page has not finished loading
  So that the app does not pull me back to the page I am leaving

  Scenario: A script fails to load while the next page is on its way
    Given I am signed in
    And I have started to navigate to the Plugins page
    When a script of the page I am leaving fails to load
    Then the Plugins page opens
