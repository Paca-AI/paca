@admin @plugins
Feature: Plugin settings
  The Plugins page (Admin > Plugins, route /admin/plugins) is titled "Plugin
  Settings" and has three tabs: "Installed" (shown by default),
  "Marketplace" and "Extension Point Layout". The Marketplace tab lists plugins from the public
  paca-plugins catalog (GET /api/v1/admin/plugins/marketplace) as cards with
  name, version, description, feature badges and an Install / Uninstall
  action, and has a "Search plugins" box that filters by name, display name
  or description. The Extension Point Layout tab lets an administrator
  reorder and hide plugin panels; when no installed plugin contributes an
  extension point it shows an empty state. The page is gated by the global
  "plugins:write" permission: users without it are redirected to the home
  page. A plugin can also contribute its own full admin page at
  /admin/plugins/{pluginId}/{slug}; an unknown plugin/slug combination
  renders the router's Not Found page. The public marketplace catalog and the
  installed-plugin list are stubbed in these scenarios, and installing,
  uninstalling and upgrading plugins are deliberately not exercised because
  they need a real, downloadable plugin package.

  @authenticated
  Rule: Access is gated by the plugins:write permission

    Background:
      Given the user already has a stored authenticated session

    Scenario: A user without plugins:write is redirected away from the Plugins page
      Given a user exists whose global role does not grant "plugins:write"
      When that user signs in and navigates to the Plugins page
      Then the user should be redirected to the Home page
      And the "Plugin Settings" heading should not be displayed

    Scenario: A user with only plugins:write can open the Plugins page
      Given a user exists whose global role grants "plugins:write"
      When that user signs in and navigates to the Plugins page
      Then the "Plugin Settings" heading should be displayed
      And the "Installed", "Marketplace" and "Extension Point Layout" tabs should be displayed

  @authenticated
  Rule: Marketplace tab

    Background:
      Given the user already has a stored authenticated session
      And the marketplace catalog contains the plugins "Time Logging" and "Release Notes"
      And no plugins are installed
      And the user has navigated to the Plugins page

    Scenario: The Installed tab is shown by default
      Then the page says no plugins are installed
      And "Browse marketplace" opens the Marketplace tab

    Scenario: A marketplace card shows its version and description and links to the plugin's page
      Then the "Time Logging" card should display its version "1.2.0"
      And the "Time Logging" card should display its description
      When the user opens "Time Logging"
      Then its page should display the "Backend" and "Frontend" feature badges
      And its page should offer an "Install" button

    Scenario: Searching the marketplace filters the plugin list
      When the user types "release" into the "Search plugins" box
      Then the marketplace should list "Release Notes"
      And the marketplace should not list "Time Logging"

    Scenario: Searching for a plugin that does not exist shows an empty state
      When the user types "no-such-plugin" into the "Search plugins" box
      Then the marketplace should display "No marketplace plugins found."

    Scenario: An empty marketplace catalog shows an empty state
      Given the marketplace catalog is empty
      When the user reloads the Plugins page
      Then the marketplace should display "No marketplace plugins found."

  @authenticated
  Rule: An installed plugin is listed and has a page of its own

    Scenario: The list can be searched and filtered by status
      Given an installed, enabled "Time Logging" plugin
      When the user searches for a name no plugin has
      Then the page says no plugins match
      And filtering by "Disabled" hides "Time Logging"

    Scenario: An installed plugin is marked on its marketplace card
      Then the "Time Logging" card should display the "Installed" badge
      And the "Time Logging" card should not offer an "Install" button

    Scenario: Its page offers to uninstall it, and asks first
      When the user opens the installed plugin and clicks "Uninstall"
      Then a confirmation is shown, and cancelling keeps the plugin

    Scenario: A newer marketplace version offers an upgrade
      Then the installed plugin's row should display "Update available"
      And its page should offer an "Upgrade to 1.2.0" button

  Rule: A plugin gets the encryption key only when an administrator allows it

    Background:
      Given the marketplace lists "Time Logging" as requesting "ENCRYPTION_KEY"
      And the user clicks "Install" on the "Time Logging" card

    Scenario: Cancelling the request installs nothing
      When the user clicks "Cancel" in the approval dialog
      Then no install request should be sent

    Scenario: Allowing the request installs with the approved key
      When the user clicks "Allow" in the approval dialog
      Then the install request should approve "ENCRYPTION_KEY"

  @authenticated
  Rule: Privileged permissions are spelled out before they are approved

    Scenario: The server refuses to install until every permission is approved
      Given a plugin asking for a secret column, any host, email and password tokens
      When an administrator installs it approving only some of them
      Then the install should be refused and name the missing permission
      And approving all of them should install it

    Scenario: The dialog lists what each permission allows
      Given the marketplace lists "Time Logging" as requesting those permissions
      When the user clicks "Install" on the "Time Logging" card
      Then the approval dialog should describe each permission
      And clicking "Allow" should send the approval

  @authenticated
  Rule: Extension Point Layout tab

    Background:
      Given the user already has a stored authenticated session
      And no plugins are installed
      And the user has navigated to the Plugins page

    Scenario: The Layout tab shows an empty state when no plugin contributes extension points
      When the user clicks the "Extension Point Layout" tab
      Then the Extension Point Layout card description should be displayed
      And the layout panel should display "No plugins with extension points are installed."

    Scenario: Switching back to the Marketplace tab shows the catalog again
      When the user clicks the "Extension Point Layout" tab
      And the user clicks the "Marketplace" tab
      Then the "Search plugins" box should be displayed

  @authenticated
  Rule: Plugin-contributed admin pages

    Background:
      Given the user already has a stored authenticated session

    # @fixme: the app currently shows its generic "Something went wrong" error state
    # here instead of a Not Found page (notFound() thrown from the route component
    # has no notFoundComponent). The spec is test.fixme until that is fixed.
    @fixme
    Scenario: Navigating to an admin page of a plugin that is not installed shows Not Found
      When the user navigates to "/admin/plugins/no-such-plugin/no-such-page"
      Then the "Not Found" page should be displayed
      And the "Plugin Settings" heading should not be displayed

  Rule: An administrator decides which other hosts a plugin may call

    Scenario: Adding a host approves it, and removing it takes it away
      Given a plugin with a backend is installed
      When the administrator adds a host name for it
      Then the host is listed as approved
      When the administrator removes it
      Then the host is gone

    Scenario: A URL in place of a host name is refused
      Given a plugin with a backend is installed
      When the administrator adds "https://gitlab.example.com/api"
      Then the page says to enter a host name only
      And no host is added

  Rule: A plugin is switched on and off from its page

    Scenario: A disabled plugin can be enabled, then uninstalled
      Given a disabled plugin is installed
      When the administrator switches it on from its page
      Then the plugin is enabled
      When the administrator uninstalls it and confirms
      Then the plugin is gone

