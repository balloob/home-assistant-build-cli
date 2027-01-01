#!/bin/bash
# Integration test orchestrator for hab CLI using empty-hass
# Usage: ./run_integration_test.sh [test_group...]
#
# Test groups: core, registry, automation, script, dashboard, helpers, template, calendar, esphome, misc, notification, integration, event, repairs, marketplace, apps
# Run all tests: ./run_integration_test.sh (no arguments)
# Run specific tests: ./run_integration_test.sh core registry

set -e

# Store orchestrator script directory before sourcing common.sh (which redefines SCRIPT_DIR)
ORCHESTRATOR_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Source common test library
source "$ORCHESTRATOR_DIR/lib/common.sh"

# Set trap for cleanup
trap cleanup EXIT

# Order of test execution (matters for dependencies)
TEST_ORDER=(core registry automation script dashboard helpers template calendar esphome misc notification integration event repairs marketplace apps management)

# Get the test function for a given group (Bash 3.x compatible - no associative arrays)
get_test_function() {
    local group="$1"
    case "$group" in
        core)         echo "run_core_tests" ;;
        registry)     echo "run_registry_tests run_person_tests run_entity_logbook_tests run_short_id_tests" ;;
        automation)   echo "run_automation_tests run_scene_tests run_short_config_id_tests" ;;
        script)       echo "run_script_tests" ;;
        dashboard)    echo "run_dashboard_tests" ;;
        helpers)      echo "run_helpers_tests" ;;
        template)     echo "run_template_tests" ;;
        calendar)     echo "run_calendar_todo_tests run_calendar_create_delete_tests" ;;
        esphome)      echo "run_esphome_tests" ;;
        misc)         echo "run_misc_tests run_category_tests run_template_render_tests run_ws_tests run_mcp_tests" ;;
        notification) echo "run_notification_tests" ;;
        integration)  echo "run_integration_tests" ;;
        event)        echo "run_event_tests" ;;
        repairs)      echo "run_repairs_tests" ;;
        marketplace)  echo "run_marketplace_tests" ;;
        apps)         echo "run_app_tests" ;;
        management)   echo "run_management_tests" ;;
        *)          echo "" ;;
    esac
}

# Source all test files
source_test_files() {
    source "$ORCHESTRATOR_DIR/test_core.sh"
    source "$ORCHESTRATOR_DIR/test_registry.sh"
    source "$ORCHESTRATOR_DIR/test_automation.sh"
    source "$ORCHESTRATOR_DIR/test_script.sh"
    source "$ORCHESTRATOR_DIR/test_dashboard.sh"
    source "$ORCHESTRATOR_DIR/test_helpers.sh"
    source "$ORCHESTRATOR_DIR/test_template.sh"
    source "$ORCHESTRATOR_DIR/test_calendar_todo.sh"
    source "$ORCHESTRATOR_DIR/test_esphome.sh"
    source "$ORCHESTRATOR_DIR/test_misc.sh"
}

# Print usage
print_usage() {
    echo "Usage: $0 [test_group...]"
    echo ""
    echo "Available test groups:"
    echo "  core       - Auth and system tests"
    echo "  registry   - Entity, device, area, floor, label tests"
    echo "  automation - Automation CRUD and trigger/condition/action tests"
    echo "  script     - Script CRUD and script-action tests"
    echo "  dashboard  - Dashboard, views, badges, sections, cards tests"
    echo "  helpers    - Helper types (input_boolean, counter, timer, group, etc.)"
    echo "  template   - Template entity tests"
    echo "  calendar      - Calendar and to-do list tests"
    echo "  esphome      - ESPHome workflows and migration tests"
    echo "  misc          - Actions, zones, backups, blueprints, categories tests"
    echo "  notification  - Persistent notification tests"
    echo "  integration   - Integration (config entry) tests"
    echo "  event         - Event bus tests"
    echo "  repairs       - Repairs/issues tests"
    echo "  marketplace   - Marketplace tests (Home Assistant 2026.11+)"
    echo "  apps          - App previews and Supervisor availability"
    echo "  management    - Integration flows, Assist, statistics, users, files, and host settings"
    echo ""
    echo "Examples:"
    echo "  $0              # Run all tests"
    echo "  $0 core         # Run only core tests"
    echo "  $0 core registry # Run core and registry tests"
}

# Run selected tests
run_tests() {
    local groups=("$@")

    # If no groups specified, run all
    if [ ${#groups[@]} -eq 0 ]; then
        groups=("${TEST_ORDER[@]}")
    fi

    # Validate test groups
    for group in "${groups[@]}"; do
        if [ "$group" = "-h" ] || [ "$group" = "--help" ]; then
            print_usage
            exit 0
        fi
        local func
        func=$(get_test_function "$group")
        if [ -z "$func" ]; then
            echo -e "${RED}Unknown test group: $group${NC}"
            print_usage
            exit 1
        fi
    done

    # Run each test group
    for group in "${groups[@]}"; do
        local funcs
        funcs=$(get_test_function "$group")
        echo -e "\n${BLUE}Running test group: $group${NC}"
        for func in $funcs; do
            $func
        done
    done
}

# Main entry point
main() {
    # Build CLI
    build_hab

    # Start empty-hass
    start_empty_hass

    echo -e "\n${YELLOW}Running integration tests...${NC}"
    echo "Config directory: $HAB_TEST_CONFIG_DIR"

    # Mark that we're running as orchestrator so test files don't start their own empty-hass
    export HAB_TEST_HASS_RUNNING=1

    # Source all test files
    source_test_files

    # Run selected tests
    run_tests "$@"

    # Print summary
    print_summary "Integration Tests"
}

# Run main with all arguments
main "$@"
