// For `npm run chaos`. Plain Node, because it uses real sockets and real time.
module.exports = {
  testEnvironment: 'node',
  testMatch: ['<rootDir>/chaos/*.test.ts'],
  transform: { '\\.ts$': ['babel-jest', { presets: ['babel-preset-expo'] }] },
};
