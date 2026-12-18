    function applyFrontPanelLEDs(status) {
      const leds = latestDisplayLEDs;
      if (leds) {
        setLed('led-tx', leds.tx ? 'led-red' : 'led-off');
        setLed('led-op', leds.operate ? 'led-orange' : 'led-off');
        setLed('led-tune', leds.tune ? 'led-yellow' : 'led-off');
        setLed('led-set', leds.set ? 'led-yellow' : 'led-off');
      } else {
        if (status && typeof status.tx === 'boolean') {
          setLed('led-tx', status.tx ? 'led-red' : 'led-off');
        } else {
          setLed('led-tx', 'led-off');
        }

        const opState = status && typeof status.operatingState === 'string' && status.operatingState
          ? status.operatingState.toLowerCase()
          : (status && typeof status.mode === 'string' ? status.mode.toLowerCase() : '');
        setLed('led-op', opState.includes('operat') ? 'led-orange' : 'led-off');
        setLed('led-tune', 'led-off');
        setLed('led-set', 'led-off');
      }

      setLed('led-on', status && status.recentContact === true ? 'led-green' : 'led-off');
      setLed('led-al', status && Array.isArray(status.activeAlarms) && status.activeAlarms.length > 0 ? 'led-red' : 'led-off');
      applyOperatorLCDIndicators();
    }
