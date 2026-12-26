#!/bin/bash
# Helper tests: helper types, input_boolean, input_number, input_text, input_select, input_button, input_datetime, counter, timer, schedule, group
# Plus config flow helpers: derivative, integration, min_max, threshold, utility_meter, statistics
# Usage: ./test_helpers.sh (standalone) or source from run_integration_test.sh

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "$SCRIPT_DIR/lib/common.sh"

run_helpers_tests() {
    log_section "Helper Tests"

    # Ensure we're authenticated
    do_auth_login

    # Test: helper list (all types)
    log_test "helper list"
    OUTPUT=$(run_hab helper list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper list ($COUNT helpers)"
    else
        fail "helper list: $OUTPUT"
    fi

	# Test: helper types
	log_test "helper types"
	OUTPUT=$(run_hab helper types)
    if echo "$OUTPUT" | jq -e '.success == true and (.data | length) > 0' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | length')
        pass "helper types ($COUNT types)"
	else
		fail "helper types: $OUTPUT"
	fi

	log_test "helper list (text mode)"
	OUTPUT=$(run_hab_text helper list)
	if ! echo "$OUTPUT" | jq . > /dev/null 2>&1; then
		pass "helper list (text mode)"
	else
		fail "helper list (text mode): got JSON instead of text"
	fi

	log_test "helper input-boolean list (text mode)"
	OUTPUT=$(run_hab_text helper input-boolean list)
	if ! echo "$OUTPUT" | jq . > /dev/null 2>&1; then
		pass "helper input-boolean list (text mode)"
	else
		fail "helper input-boolean list (text mode): got JSON instead of text"
	fi

    # ==========================================================================
    # Input Boolean Helper Tests
    # ==========================================================================
    log_test "helper input-boolean list"
    OUTPUT=$(run_hab helper input-boolean list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper input-boolean list ($COUNT helpers)"
    else
        fail "helper input-boolean list: $OUTPUT"
    fi

    log_test "helper input-boolean create"
    OUTPUT=$(run_hab helper input-boolean create "Test Boolean" --icon "mdi:toggle-switch")
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        INPUT_BOOLEAN_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper input-boolean create (id: $INPUT_BOOLEAN_ID)"

        log_test "helper input-boolean delete"
        OUTPUT=$(run_hab helper input-boolean delete "$INPUT_BOOLEAN_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper input-boolean delete"
        else
            fail "helper input-boolean delete: $OUTPUT"
        fi
    else
        fail "helper input-boolean create: $OUTPUT"
    fi

    # ==========================================================================
    # Input Number Helper Tests
    # ==========================================================================
    log_test "helper input-number list"
    OUTPUT=$(run_hab helper input-number list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper input-number list ($COUNT helpers)"
    else
        fail "helper input-number list: $OUTPUT"
    fi

    log_test "helper input-number create"
    OUTPUT=$(run_hab helper input-number create "Test Number" --min 0 --max 100 --step 5 --unit "%")
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        INPUT_NUMBER_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper input-number create (id: $INPUT_NUMBER_ID)"

        log_test "helper input-number delete"
        OUTPUT=$(run_hab helper input-number delete "$INPUT_NUMBER_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper input-number delete"
        else
            fail "helper input-number delete: $OUTPUT"
        fi
    else
        fail "helper input-number create: $OUTPUT"
    fi

    # ==========================================================================
    # Input Text Helper Tests
    # ==========================================================================
    log_test "helper input-text list"
    OUTPUT=$(run_hab helper input-text list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper input-text list ($COUNT helpers)"
    else
        fail "helper input-text list: $OUTPUT"
    fi

    log_test "helper input-text create"
    OUTPUT=$(run_hab helper input-text create "Test Text" --min 0 --max 50)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        INPUT_TEXT_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper input-text create (id: $INPUT_TEXT_ID)"

        log_test "helper input-text delete"
        OUTPUT=$(run_hab helper input-text delete "$INPUT_TEXT_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper input-text delete"
        else
            fail "helper input-text delete: $OUTPUT"
        fi
    else
        fail "helper input-text create: $OUTPUT"
    fi

    # ==========================================================================
    # Input Select Helper Tests
    # ==========================================================================
    log_test "helper input-select list"
    OUTPUT=$(run_hab helper input-select list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper input-select list ($COUNT helpers)"
    else
        fail "helper input-select list: $OUTPUT"
    fi

    log_test "helper input-select create"
    OUTPUT=$(run_hab helper input-select create "Test Select" --options "Option1,Option2,Option3")
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        INPUT_SELECT_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper input-select create (id: $INPUT_SELECT_ID)"

        log_test "helper input-select delete"
        OUTPUT=$(run_hab helper input-select delete "$INPUT_SELECT_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper input-select delete"
        else
            fail "helper input-select delete: $OUTPUT"
        fi
    else
        fail "helper input-select create: $OUTPUT"
    fi

    # ==========================================================================
    # Counter Helper Tests
    # ==========================================================================
    log_test "helper counter list"
    OUTPUT=$(run_hab helper counter list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper counter list ($COUNT helpers)"
    else
        fail "helper counter list: $OUTPUT"
    fi

    log_test "helper counter create"
    OUTPUT=$(run_hab helper counter create "Test Counter" --initial 0 --step 1 --minimum 0 --maximum 100)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNTER_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper counter create (id: $COUNTER_ID)"

        log_test "helper counter delete"
        OUTPUT=$(run_hab helper counter delete "$COUNTER_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper counter delete"
        else
            fail "helper counter delete: $OUTPUT"
        fi
    else
        fail "helper counter create: $OUTPUT"
    fi

    # ==========================================================================
    # Timer Helper Tests
    # ==========================================================================
    log_test "helper timer list"
    OUTPUT=$(run_hab helper timer list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper timer list ($COUNT helpers)"
    else
        fail "helper timer list: $OUTPUT"
    fi

    log_test "helper timer create"
    OUTPUT=$(run_hab helper timer create "Test Timer" --duration "00:05:00")
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        TIMER_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper timer create (id: $TIMER_ID)"

        log_test "helper timer delete"
        OUTPUT=$(run_hab helper timer delete "$TIMER_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper timer delete"
        else
            fail "helper timer delete: $OUTPUT"
        fi
    else
        fail "helper timer create: $OUTPUT"
    fi

    # ==========================================================================
    # Input Button Helper Tests
    # ==========================================================================
    log_test "helper input-button list"
    OUTPUT=$(run_hab helper input-button list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper input-button list ($COUNT helpers)"
    else
        fail "helper input-button list: $OUTPUT"
    fi

    log_test "helper input-button create"
    OUTPUT=$(run_hab helper input-button create "Test Button" --icon "mdi:button-pointer")
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        INPUT_BUTTON_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper input-button create (id: $INPUT_BUTTON_ID)"

        log_test "helper input-button delete"
        OUTPUT=$(run_hab helper input-button delete "$INPUT_BUTTON_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper input-button delete"
        else
            fail "helper input-button delete: $OUTPUT"
        fi
    else
        fail "helper input-button create: $OUTPUT"
    fi

    # ==========================================================================
    # Input Datetime Helper Tests
    # ==========================================================================
    log_test "helper input-datetime list"
    OUTPUT=$(run_hab helper input-datetime list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper input-datetime list ($COUNT helpers)"
    else
        fail "helper input-datetime list: $OUTPUT"
    fi

    log_test "helper input-datetime create (date only)"
    OUTPUT=$(run_hab helper input-datetime create "Test Date" --has-date --icon "mdi:calendar")
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        INPUT_DATETIME_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper input-datetime create date only (id: $INPUT_DATETIME_ID)"

        log_test "helper input-datetime delete (date)"
        OUTPUT=$(run_hab helper input-datetime delete "$INPUT_DATETIME_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper input-datetime delete (date)"
        else
            fail "helper input-datetime delete (date): $OUTPUT"
        fi
    else
        fail "helper input-datetime create (date only): $OUTPUT"
    fi

    log_test "helper input-datetime create (time only)"
    OUTPUT=$(run_hab helper input-datetime create "Test Time" --has-time --icon "mdi:clock")
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        INPUT_DATETIME_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper input-datetime create time only (id: $INPUT_DATETIME_ID)"

        log_test "helper input-datetime delete (time)"
        OUTPUT=$(run_hab helper input-datetime delete "$INPUT_DATETIME_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper input-datetime delete (time)"
        else
            fail "helper input-datetime delete (time): $OUTPUT"
        fi
    else
        fail "helper input-datetime create (time only): $OUTPUT"
    fi

    log_test "helper input-datetime create (date and time)"
    OUTPUT=$(run_hab helper input-datetime create "Test DateTime" --has-date --has-time)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        INPUT_DATETIME_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper input-datetime create date+time (id: $INPUT_DATETIME_ID)"

        log_test "helper input-datetime delete (datetime)"
        OUTPUT=$(run_hab helper input-datetime delete "$INPUT_DATETIME_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper input-datetime delete (datetime)"
        else
            fail "helper input-datetime delete (datetime): $OUTPUT"
        fi
    else
        fail "helper input-datetime create (date and time): $OUTPUT"
    fi

    # ==========================================================================
    # Schedule Helper Tests
    # ==========================================================================
    log_test "helper schedule list"
    OUTPUT=$(run_hab helper schedule list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper schedule list ($COUNT helpers)"
    else
        fail "helper schedule list: $OUTPUT"
    fi

    log_test "helper schedule create"
    OUTPUT=$(run_hab helper schedule create "Test Schedule" --icon "mdi:calendar-clock")
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        SCHEDULE_ID=$(echo "$OUTPUT" | jq -r '.data.id // empty')
        pass "helper schedule create (id: $SCHEDULE_ID)"

        log_test "helper schedule delete"
        OUTPUT=$(run_hab helper schedule delete "$SCHEDULE_ID")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper schedule delete"
        else
            fail "helper schedule delete: $OUTPUT"
        fi
    else
        fail "helper schedule create: $OUTPUT"
    fi

    # ==========================================================================
    # Group Helper Tests (uses config entry flow via REST API)
    # ==========================================================================
    log_test "helper group list"
    OUTPUT=$(run_hab helper group list)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
        pass "helper group list ($COUNT groups)"
    else
        fail "helper group list: $OUTPUT"
    fi

    # Create template sensors to use in the group test (groups require matching domain entities)
    log_test "helper group create (setup: create template sensors)"
    OUTPUT1=$(run_hab helper template create "Group Test Sensor 1" --type sensor --state "{{ 25 }}" --unit "°C")
    OUTPUT2=$(run_hab helper template create "Group Test Sensor 2" --type sensor --state "{{ 30 }}" --unit "°C")
    if echo "$OUTPUT1" | jq -e '.success == true' > /dev/null 2>&1 && \
       echo "$OUTPUT2" | jq -e '.success == true' > /dev/null 2>&1; then
        GROUP_SENSOR1_ENTRY_ID=$(echo "$OUTPUT1" | jq -r '.data.entry_id // empty')
        GROUP_SENSOR2_ENTRY_ID=$(echo "$OUTPUT2" | jq -r '.data.entry_id // empty')
        # Template sensors get entity IDs like sensor.group_test_sensor_1
        GROUP_SENSOR1_ENTITY="sensor.group_test_sensor_1"
        GROUP_SENSOR2_ENTITY="sensor.group_test_sensor_2"
        pass "helper group create setup (created $GROUP_SENSOR1_ENTITY, $GROUP_SENSOR2_ENTITY)"

        # Give Home Assistant a moment to create the entities
        sleep 1

        log_test "helper group create"
        # Groups use config entry flow - entities must match the group type domain
        OUTPUT=$(run_hab helper group create "Test Sensor Group" --type sensor --entities "$GROUP_SENSOR1_ENTITY,$GROUP_SENSOR2_ENTITY")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            GROUP_ENTRY_ID=$(echo "$OUTPUT" | jq -r '.data.entry_id // empty')
            pass "helper group create (entry_id: $GROUP_ENTRY_ID)"

            log_test "helper group update (members change, entity id survives)"
            sleep 1
            OUTPUT=$(run_hab helper group update sensor.test_sensor_group --members "$GROUP_SENSOR1_ENTITY")
            if echo "$OUTPUT" | jq -e '.success == true and .data.saved == true and .data.verified == true and .data.members_after == ["'"$GROUP_SENSOR1_ENTITY"'"]' > /dev/null 2>&1 \
                && run_hab entity get sensor.test_sensor_group --json | jq -e '.success == true' > /dev/null 2>&1; then
                pass "helper group update"
            else
                fail "helper group update: $OUTPUT"
            fi

            log_test "helper group delete"
            OUTPUT=$(run_hab helper group delete "$GROUP_ENTRY_ID")
            if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
                pass "helper group delete"
            else
                fail "helper group delete: $OUTPUT"
            fi
        else
            fail "helper group create: $OUTPUT"
        fi

        log_test "helper delete (group by entity_id)"
        OUTPUT=$(run_hab helper group create "Test Delete Group" --type sensor --entities "$GROUP_SENSOR1_ENTITY,$GROUP_SENSOR2_ENTITY")
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            sleep 1
            OUTPUT=$(run_hab helper delete sensor.test_delete_group --force)
            if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
                pass "helper delete (group by entity_id)"
            else
                fail "helper delete (group by entity_id): $OUTPUT"
            fi
        else
            fail "helper delete (group by entity_id) setup: $OUTPUT"
        fi

        # Cleanup the template sensors we created for the group test
        run_hab helper template delete "$GROUP_SENSOR1_ENTRY_ID" > /dev/null 2>&1
        run_hab helper template delete "$GROUP_SENSOR2_ENTRY_ID" > /dev/null 2>&1
    else
        fail "helper group create setup: failed to create template sensors for group test"
    fi

    # ==========================================================================
    # Config Flow-Based Helper Tests
    # These helpers require a source sensor, so we create a template sensor first
    # ==========================================================================

    # Create a source sensor for config flow helper tests
    log_test "config flow helpers (setup: create source template sensor)"
    OUTPUT=$(run_hab helper template create "Config Flow Test Source" --type sensor --state "{{ 500 }}" --unit "W" --device-class power)
    if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
        CF_SOURCE_ENTRY_ID=$(echo "$OUTPUT" | jq -r '.data.entry_id // empty')
        CF_SOURCE_ENTITY="sensor.config_flow_test_source"
        pass "config flow helpers setup (source: $CF_SOURCE_ENTITY)"

        # Give Home Assistant a moment to create the entity
        sleep 1

        # ==========================================================================
        # Derivative Helper Tests
        # ==========================================================================
        log_test "helper derivative list"
        OUTPUT=$(run_hab helper derivative list)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
            pass "helper derivative list ($COUNT helpers)"
        else
            fail "helper derivative list: $OUTPUT"
        fi

        log_test "helper derivative create"
        OUTPUT=$(run_hab helper derivative create "Test Derivative" --source "$CF_SOURCE_ENTITY" --unit-time h --round 2)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            DERIVATIVE_ENTRY_ID=$(echo "$OUTPUT" | jq -r '.data.entry_id // empty')
            pass "helper derivative create (entry_id: $DERIVATIVE_ENTRY_ID)"

            log_test "helper derivative delete"
            OUTPUT=$(run_hab helper derivative delete "$DERIVATIVE_ENTRY_ID")
            if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
                pass "helper derivative delete"
            else
                fail "helper derivative delete: $OUTPUT"
            fi
        else
            fail "helper derivative create: $OUTPUT"
        fi

        # ==========================================================================
        # Integration (Integral) Helper Tests
        # ==========================================================================
        log_test "helper integration list"
        OUTPUT=$(run_hab helper integration list)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
            pass "helper integration list ($COUNT helpers)"
        else
            fail "helper integration list: $OUTPUT"
        fi

        log_test "helper integration create"
        OUTPUT=$(run_hab helper integration create "Test Integration" --source "$CF_SOURCE_ENTITY" --unit-time h --method trapezoidal)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            INTEGRATION_ENTRY_ID=$(echo "$OUTPUT" | jq -r '.data.entry_id // empty')
            pass "helper integration create (entry_id: $INTEGRATION_ENTRY_ID)"

            log_test "helper integration delete"
            OUTPUT=$(run_hab helper integration delete "$INTEGRATION_ENTRY_ID")
            if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
                pass "helper integration delete"
            else
                fail "helper integration delete: $OUTPUT"
            fi
        else
            fail "helper integration create: $OUTPUT"
        fi

        # ==========================================================================
        # Min/Max Helper Tests (needs multiple source sensors)
        # ==========================================================================
        # Create a second source for min/max tests
        OUTPUT2=$(run_hab helper template create "Config Flow Test Source 2" --type sensor --state "{{ 600 }}" --unit "W" --device-class power)
        if echo "$OUTPUT2" | jq -e '.success == true' > /dev/null 2>&1; then
            CF_SOURCE2_ENTRY_ID=$(echo "$OUTPUT2" | jq -r '.data.entry_id // empty')
            CF_SOURCE2_ENTITY="sensor.config_flow_test_source_2"

            # Give Home Assistant a moment to create the entity
            sleep 1

            log_test "helper min-max list"
            OUTPUT=$(run_hab helper min-max list)
            if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
                COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
                pass "helper min-max list ($COUNT helpers)"
            else
                fail "helper min-max list: $OUTPUT"
            fi

            log_test "helper min-max create"
            OUTPUT=$(run_hab helper min-max create "Test Min Max" --entities "$CF_SOURCE_ENTITY,$CF_SOURCE2_ENTITY" --type mean --round 2)
            if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
                MINMAX_ENTRY_ID=$(echo "$OUTPUT" | jq -r '.data.entry_id // empty')
                pass "helper min-max create (entry_id: $MINMAX_ENTRY_ID)"

                log_test "helper min-max delete"
                OUTPUT=$(run_hab helper min-max delete "$MINMAX_ENTRY_ID")
                if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
                    pass "helper min-max delete"
                else
                    fail "helper min-max delete: $OUTPUT"
                fi
            else
                fail "helper min-max create: $OUTPUT"
            fi

            # Cleanup second source
            run_hab helper template delete "$CF_SOURCE2_ENTRY_ID" > /dev/null 2>&1
        else
            fail "helper min-max setup: failed to create second source sensor"
        fi

        # ==========================================================================
        # Threshold Helper Tests (requires sensor domain entity)
        # ==========================================================================
        log_test "helper threshold list"
        OUTPUT=$(run_hab helper threshold list)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
            pass "helper threshold list ($COUNT helpers)"
        else
            fail "helper threshold list: $OUTPUT"
        fi

        log_test "helper threshold create"
        OUTPUT=$(run_hab helper threshold create "Test Threshold" --entity "$CF_SOURCE_ENTITY" --upper 750 --hysteresis 10)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            THRESHOLD_ENTRY_ID=$(echo "$OUTPUT" | jq -r '.data.entry_id // empty')
            pass "helper threshold create (entry_id: $THRESHOLD_ENTRY_ID)"

            log_test "helper threshold delete"
            OUTPUT=$(run_hab helper threshold delete "$THRESHOLD_ENTRY_ID")
            if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
                pass "helper threshold delete"
            else
                fail "helper threshold delete: $OUTPUT"
            fi
        else
            fail "helper threshold create: $OUTPUT"
        fi

        # ==========================================================================
        # Utility Meter Helper Tests (requires sensor domain entity)
        # ==========================================================================
        log_test "helper utility-meter list"
        OUTPUT=$(run_hab helper utility-meter list)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
            pass "helper utility-meter list ($COUNT helpers)"
        else
            fail "helper utility-meter list: $OUTPUT"
        fi

        log_test "helper utility-meter create"
        OUTPUT=$(run_hab helper utility-meter create "Test Utility Meter" --source "$CF_SOURCE_ENTITY" --cycle daily)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            UTILITY_METER_ENTRY_ID=$(echo "$OUTPUT" | jq -r '.data.entry_id // empty')
            pass "helper utility-meter create (entry_id: $UTILITY_METER_ENTRY_ID)"

            log_test "helper utility-meter delete"
            OUTPUT=$(run_hab helper utility-meter delete "$UTILITY_METER_ENTRY_ID")
            if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
                pass "helper utility-meter delete"
            else
                fail "helper utility-meter delete: $OUTPUT"
            fi
        else
            fail "helper utility-meter create: $OUTPUT"
        fi

        log_test "helper utility-meter create (quarter-hourly)"
        OUTPUT=$(run_hab helper utility-meter create "Test Quarter Hourly Meter" --source "$CF_SOURCE_ENTITY" --cycle quarter-hourly)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper utility-meter create (quarter-hourly)"
            run_hab helper utility-meter delete "$(echo "$OUTPUT" | jq -r '.data.entry_id')" > /dev/null 2>&1
        else
            fail "helper utility-meter create (quarter-hourly): $OUTPUT"
        fi

        # ==========================================================================
        # Statistics Helper Tests (requires sensor or binary_sensor domain entity)
        # ==========================================================================
        log_test "helper statistics list"
        OUTPUT=$(run_hab helper statistics list)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            COUNT=$(echo "$OUTPUT" | jq '.data | if . == null then 0 else length end')
            pass "helper statistics list ($COUNT helpers)"
        else
            fail "helper statistics list: $OUTPUT"
        fi

        log_test "helper statistics create"
        OUTPUT=$(run_hab helper statistics create "Test Statistics" --entity "$CF_SOURCE_ENTITY" --characteristic mean --sampling-size 100)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            STATISTICS_ENTRY_ID=$(echo "$OUTPUT" | jq -r '.data.entry_id // empty')
            pass "helper statistics create (entry_id: $STATISTICS_ENTRY_ID)"

            log_test "helper statistics delete"
            OUTPUT=$(run_hab helper statistics delete "$STATISTICS_ENTRY_ID")
            if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
                pass "helper statistics delete"
            else
                fail "helper statistics delete: $OUTPUT"
            fi
        else
            fail "helper statistics create: $OUTPUT"
        fi

        log_test "helper statistics create (value_max)"
        OUTPUT=$(run_hab helper statistics create "Test Statistics Max" --entity "$CF_SOURCE_ENTITY" --characteristic value_max --sampling-size 100)
        if echo "$OUTPUT" | jq -e '.success == true' > /dev/null 2>&1; then
            pass "helper statistics create (value_max)"
            run_hab helper statistics delete "$(echo "$OUTPUT" | jq -r '.data.entry_id')" > /dev/null 2>&1
        else
            fail "helper statistics create (value_max): $OUTPUT"
        fi

        # Cleanup the source sensor we created for config flow helper tests
        run_hab helper template delete "$CF_SOURCE_ENTRY_ID" > /dev/null 2>&1
    else
        fail "config flow helpers setup: failed to create source sensor"
    fi
}

# Run standalone if executed directly
if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then
    init_standalone_test "Helper Tests"
    run_helpers_tests
    print_summary "Helper Tests"
    exit $?
fi
