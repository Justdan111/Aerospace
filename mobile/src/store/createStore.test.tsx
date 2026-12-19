import { act, render, screen } from '@testing-library/react-native';
import { Text } from 'react-native';

import { createStore, useStore } from './createStore';

test('tells subscribers about changes only', () => {
  const store = createStore({ n: 1 });
  const listener = jest.fn();
  const unsubscribe = store.subscribe(listener);
  store.set(store.get());
  expect(listener).not.toHaveBeenCalled();
  store.set({ n: 2 });
  expect(listener).toHaveBeenCalledTimes(1);
  unsubscribe();
  store.set({ n: 3 });
  expect(listener).toHaveBeenCalledTimes(1);
});

test('a component re-renders only when its selected part changes', async () => {
  const store = createStore({ a: 1, b: 1 });
  let renders = 0;
  function ShowA() {
    const a = useStore(store, (s) => s.a);
    renders++;
    return <Text>a is {a}</Text>;
  }
  await render(<ShowA />);
  const first = renders;
  await act(() => store.set({ a: 1, b: 2 }));
  expect(renders).toBe(first);
  await act(() => store.set({ a: 5, b: 2 }));
  expect(screen.getByText('a is 5')).toBeTruthy();
});
