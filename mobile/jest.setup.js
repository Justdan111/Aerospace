/* global jest */
// The native parts that do not exist outside a phone.
jest.mock('@react-native-async-storage/async-storage', () =>
  require('@react-native-async-storage/async-storage/jest/async-storage-mock'),
);
jest.mock('@react-native-community/netinfo', () =>
  require('@react-native-community/netinfo/jest/netinfo-mock.js'),
);
jest.mock('expo-haptics', () => ({
  notificationAsync: jest.fn(() => Promise.resolve()),
  NotificationFeedbackType: { Error: 'error', Warning: 'warning' },
}));
jest.mock('expo-keep-awake', () => ({ useKeepAwake: jest.fn() }));
jest.mock('react-native-maps', () => {
  const { View } = require('react-native');
  const part = (name) => jest.fn((props) => <View testID={name} {...props} />);
  return {
    __esModule: true,
    default: part('map'),
    Polygon: part('polygon'),
    Polyline: part('polyline'),
    Marker: part('marker'),
  };
});
