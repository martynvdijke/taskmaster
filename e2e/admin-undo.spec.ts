import {
  test,
  expect,
  createPerson,
  createEpisode,
  createTask,
  replaceTaskScores,
  loginUI,
  confirmDialog,
  getState,
} from './support';

function taskPoints(state: Awaited<ReturnType<typeof getState>>, taskId: number): number[] {
  return state.scores
    .filter((score) => score.taskId === taskId)
    .map((score) => score.points)
    .sort((a, b) => a - b);
}

test.describe('admin undo', () => {
  test('a saved score offers Undo, which restores the previous scores', async ({ page, admin }) => {
    const alice = await createPerson(admin, 'Undo Alice E2E');
    const episode = await createEpisode(admin, 'Undo Episode E2E', 1);
    const task = await createTask(admin, episode.id, 'Undo Task E2E');

    await replaceTaskScores(admin, task.id, [{ personId: alice.id, points: 5 }]);

    await loginUI(page);

    // Replace the task score through the console.
    await page.locator('#upload-episode').selectOption(String(episode.id));
    await page.locator('#score-task').selectOption(String(task.id));
    await page.locator('#score-subject').selectOption(String(alice.id));
    await page.locator('#score-points').fill('9');
    await page.locator('#add-row-btn').click();
    await expect(page.locator('#draft-count')).toContainText('1 row staged');
    await page.locator('#save-scores').click();
    await confirmDialog(page);

    await expect
      .poll(async () => taskPoints(await getState(admin), task.id))
      .toEqual([9]);

    // The success toast carries the Undo action.
    const undoAction = page.locator('.toast--with-action .toast__action');
    await expect(undoAction).toHaveText('Undo');
    await undoAction.click();

    await expect(page.locator('.toast--success').filter({ hasText: 'Undid' })).toBeVisible();
    await expect
      .poll(async () => taskPoints(await getState(admin), task.id))
      .toEqual([5]);

    // The newest journal entry is now undone; a second attempt is a calm 409.
    await page.evaluate(() => {
      const button = document.getElementById('undo-btn');
      if (button) button.hidden = false;
    });
    await page.locator('#undo-btn').click();
    await expect(page.locator('.toast--info').filter({ hasText: 'Nothing to undo.' })).toBeVisible();
    await expect(page.locator('#undo-btn')).toBeHidden();
  });
});
